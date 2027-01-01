package storage

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"regexp"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/builtinmodules"
)

const MaxImageJobPromptBytes = 4096
const MaxImageJobsPerDay = 1000
const imageJobLease = 2 * time.Minute

var ErrImageGenerationDisabled = errors.New("image generation is disabled")
var ErrImageJobQuota = errors.New("daily image job limit reached")
var ErrImageJobForbidden = errors.New("image job operation is forbidden")
var imageJobCode = regexp.MustCompile(`^[a-z][a-z0-9_]{0,63}$`)

// ImageJobInput requests one fixed 512 by 512 image from a configured provider.
// ProviderFingerprint identifies the configured provider, not user input.
type ImageJobInput struct {
	SiteID, ActorID, RequestID         uuid.UUID
	Model, ProviderFingerprint, Prompt string
	DailyLimit                         int
}

// ImageJob deliberately excludes the private prompt and provider job identity.
type ImageJob struct {
	ProviderFingerprint string     `json:"-"`
	ProviderMismatch    bool       `json:"provider_mismatch,omitempty"`
	ID                  uuid.UUID  `json:"id"`
	State               string     `json:"state"`
	Model               string     `json:"model"`
	CreatedAt           time.Time  `json:"created_at"`
	UpdatedAt           time.Time  `json:"updated_at"`
	VersionID           *uuid.UUID `json:"version_id,omitempty"`
	Code                string     `json:"code,omitempty"`
}

// ImageJobClaim is an attempt-scoped capability, never an HTTP response.
type ImageJobClaim struct {
	ImageJob
	SiteID     uuid.UUID `json:"-"`
	ActorID    uuid.UUID `json:"-"`
	WorkerID   uuid.UUID `json:"-"`
	Token      uuid.UUID `json:"-"`
	Prompt     string    `json:"-"`
	ProviderID string    `json:"-"`
}

type imageJobRecord struct {
	ImageJobClaim
	fingerprint string
	availableAt time.Time
}

const imageJobViewColumns = `job_id,state,model,created_at,updated_at,version_id,outcome_code,provider_fingerprint`
const imageJobColumns = imageJobViewColumns + `,
	site_id,actor_id,lease_owner,lease_token,prompt,provider_id,fingerprint,available_at`

func scanImageJobView(row interface{ Scan(...any) error }) (ImageJob, error) {
	var job ImageJob
	var version uuid.NullUUID
	err := row.Scan(&job.ID, &job.State, &job.Model, &job.CreatedAt, &job.UpdatedAt, &version, &job.Code, &job.ProviderFingerprint)
	if errors.Is(err, sql.ErrNoRows) {
		return job, ErrNotFound
	}
	if version.Valid {
		job.VersionID = &version.UUID
	}
	return job, err
}

func scanImageJob(row interface{ Scan(...any) error }) (imageJobRecord, error) {
	var record imageJobRecord
	var owner, token, version uuid.NullUUID
	err := row.Scan(&record.ID, &record.State, &record.Model, &record.CreatedAt, &record.UpdatedAt, &version, &record.Code, &record.ProviderFingerprint,
		&record.SiteID, &record.ActorID, &owner, &token, &record.Prompt, &record.ProviderID, &record.fingerprint, &record.availableAt)
	if errors.Is(err, sql.ErrNoRows) {
		return record, ErrNotFound
	}
	record.WorkerID, record.Token = owner.UUID, token.UUID
	if version.Valid {
		record.VersionID = &version.UUID
	}
	return record, err
}

func canonicalImageJob(in ImageJobInput) (ImageJobInput, string, error) {
	in.Prompt = strings.TrimSpace(normalizeImageJobLineBreaks(in.Prompt))
	fingerprint, err := imageJobFingerprint(in)
	return in, fingerprint, err
}

func normalizeImageJobLineBreaks(prompt string) string {
	return strings.ReplaceAll(strings.ReplaceAll(prompt, "\r\n", "\n"), "\r", "\n")
}

func validImageJobPrompt(prompt string) bool {
	return len(prompt) <= MaxImageJobPromptBytes && strings.TrimSpace(prompt) != "" && utf8.ValidString(prompt) &&
		strings.IndexFunc(prompt, func(r rune) bool { return unicode.IsControl(r) && r != '\n' && r != '\t' }) < 0
}

func imageJobFingerprint(in ImageJobInput) (string, error) {
	if in.SiteID == uuid.Nil || in.ActorID == uuid.Nil || in.RequestID == uuid.Nil || !mailLine(in.Model, 200) ||
		strings.TrimSpace(in.Model) != in.Model || !downloadDigest(in.ProviderFingerprint) ||
		in.DailyLimit < 1 || in.DailyLimit > MaxImageJobsPerDay || !validImageJobPrompt(in.Prompt) {
		return "", ErrInvalid
	}
	canonical, _ := json.Marshal(struct{ Model, Provider, Prompt string }{in.Model, in.ProviderFingerprint, in.Prompt})
	digest := sha256.Sum256(canonical)
	return hex.EncodeToString(digest[:]), nil
}

func (s *Store) imageJobOperator(ctx context.Context, tx *sql.Tx, site, actor uuid.UUID) error {
	grant, err := s.lockSiteUserGrant(ctx, tx, site, actor)
	if errors.Is(err, ErrNotFound) {
		return ErrImageJobForbidden
	}
	if err != nil {
		return err
	}
	if !grant.Access().Place(CapMedia, WholeSite) {
		return ErrImageJobForbidden
	}
	return nil
}

// ReplayImageJob checks for an idempotent replay of an already-created image
// job when the active daily quota is paused (0). It never allocates new quota.
func (s *Store) ReplayImageJob(ctx context.Context, input ImageJobInput) (ImageJob, error) {
	probe := input
	probe.DailyLimit = 1
	in, fingerprint, err := canonicalImageJob(probe)
	if err != nil {
		return ImageJob{}, err
	}
	var result ImageJob
	err = s.runWrite(ctx, func(tx *sql.Tx) error {
		if err := s.imageJobOperator(ctx, tx, in.SiteID, in.ActorID); err != nil {
			return err
		}
		prior, err := scanImageJob(tx.QueryRowContext(ctx, s.bind(`SELECT `+imageJobColumns+` FROM image_jobs WHERE site_id=? AND job_id=? FOR UPDATE`), s.id(in.SiteID), s.id(in.RequestID)))
		if errors.Is(err, ErrNotFound) {
			return ErrImageJobQuota
		}
		if err != nil {
			return err
		}
		if prior.ActorID != in.ActorID || prior.fingerprint != fingerprint {
			return ErrConflict
		}
		result = prior.ImageJob
		return nil
	})
	if err != nil {
		return ImageJob{}, err
	}
	return result, nil
}

// CreateImageJob compares a replay before reserving one UTC daily job slot.
// The site budget row serializes both first-row creation and concurrent retries.
func (s *Store) CreateImageJob(ctx context.Context, input ImageJobInput) (ImageJob, bool, error) {
	in, fingerprint, err := canonicalImageJob(input)
	if err != nil {
		return ImageJob{}, false, err
	}
	var result ImageJob
	var created bool
	err = s.runWrite(ctx, func(tx *sql.Tx) error {
		if err := s.imageJobOperator(ctx, tx, in.SiteID, in.ActorID); err != nil {
			return err
		}
		var err error
		result, created, err = s.createImageJobLocked(ctx, tx, in, fingerprint)
		return err
	})
	if err != nil {
		return ImageJob{}, false, err
	}
	return result, created, nil
}

// createImageJobLocked shares the quota and idempotence transaction with callers
// that already hold the acting operator's grant.
func (s *Store) createImageJobLocked(ctx context.Context, tx *sql.Tx, in ImageJobInput, fingerprint string) (ImageJob, bool, error) {
	now, err := s.outboxNow(ctx, tx)
	if err != nil {
		return ImageJob{}, false, err
	}
	day := now.UTC().Format("2006-01-02")
	insert := `INSERT INTO image_job_daily_limits(site_id,day_utc,jobs_created) VALUES (?,?,0)`
	if s.engine == PostgreSQL {
		insert += ` ON CONFLICT(site_id) DO NOTHING`
	} else {
		insert += ` ON DUPLICATE KEY UPDATE jobs_created=jobs_created`
	}
	if _, err = tx.ExecContext(ctx, s.bind(insert), s.id(in.SiteID), day); err != nil {
		return ImageJob{}, false, err
	}
	var savedDay string
	var used int
	// The UTC day is a fixed ISO date string, independent of driver date conversion.
	if err = tx.QueryRowContext(ctx, s.bind(`SELECT day_utc,jobs_created FROM image_job_daily_limits WHERE site_id=? FOR UPDATE`), s.id(in.SiteID)).Scan(&savedDay, &used); err != nil {
		return ImageJob{}, false, err
	}
	// Lock waits may cross midnight. Use the database wall clock after the
	// lock, and never move a reservation bucket backwards with a clock step.
	now, err = s.outboxNow(ctx, tx)
	if err != nil {
		return ImageJob{}, false, err
	}
	day = now.UTC().Format("2006-01-02")
	prior, err := scanImageJob(tx.QueryRowContext(ctx, s.bind(`SELECT `+imageJobColumns+` FROM image_jobs WHERE site_id=? AND job_id=? FOR UPDATE`), s.id(in.SiteID), s.id(in.RequestID)))
	if err == nil {
		if prior.ActorID != in.ActorID || prior.fingerprint != fingerprint {
			return ImageJob{}, false, ErrConflict
		}
		return prior.ImageJob, false, nil
	}
	if !errors.Is(err, ErrNotFound) {
		return ImageJob{}, false, err
	}
	enabled, err := s.moduleOnTx(ctx, tx, builtinmodules.ImageGeneration)
	if err != nil {
		return ImageJob{}, false, err
	}
	if !enabled {
		return ImageJob{}, false, ErrImageGenerationDisabled
	}
	if day > savedDay {
		used = 0
	} else if day < savedDay {
		day = savedDay
	}
	if used >= in.DailyLimit {
		return ImageJob{}, false, ErrImageJobQuota
	}
	_, err = tx.ExecContext(ctx, s.bind(`INSERT INTO image_jobs(site_id,job_id,actor_id,fingerprint,provider_fingerprint,model,prompt,provider_id,state,outcome_code,created_at,updated_at,available_at)
		VALUES (?,?,?,?,?,?,?,'','queued','',?,?,?)`), s.id(in.SiteID), s.id(in.RequestID), s.id(in.ActorID), fingerprint, in.ProviderFingerprint, in.Model, in.Prompt, now, now, now)
	if err != nil {
		return ImageJob{}, false, err
	}
	if _, err = tx.ExecContext(ctx, s.bind(`UPDATE image_job_daily_limits SET day_utc=?,jobs_created=? WHERE site_id=?`), day, used+1, s.id(in.SiteID)); err != nil {
		return ImageJob{}, false, err
	}
	return ImageJob{ID: in.RequestID, State: "queued", ProviderFingerprint: in.ProviderFingerprint, Model: in.Model, CreatedAt: now, UpdatedAt: now}, true, nil
}

func (s *Store) ImageJob(ctx context.Context, site, id uuid.UUID) (ImageJob, error) {
	if site == uuid.Nil || id == uuid.Nil {
		return ImageJob{}, ErrInvalid
	}
	return scanImageJobView(s.db.QueryRowContext(ctx, s.bind(`SELECT `+imageJobViewColumns+` FROM image_jobs WHERE site_id=? AND job_id=?`), s.id(site), s.id(id)))
}

// ImageJobs lists redacted site statuses by creation time and a stable UUID tie-breaker.
func (s *Store) ImageJobs(ctx context.Context, site, before uuid.UUID, limit int) ([]ImageJob, error) {
	if site == uuid.Nil || limit < 1 || limit > 101 {
		return nil, ErrInvalid
	}
	query := `SELECT ` + imageJobViewColumns + ` FROM image_jobs WHERE site_id=?`
	args := []any{s.id(site)}
	if before != uuid.Nil {
		var created time.Time
		if err := s.db.QueryRowContext(ctx, s.bind(`SELECT created_at FROM image_jobs WHERE site_id=? AND job_id=?`), s.id(site), s.id(before)).Scan(&created); errors.Is(err, sql.ErrNoRows) {
			return nil, ErrNotFound
		} else if err != nil {
			return nil, err
		}
		query += ` AND (created_at<? OR (created_at=? AND job_id<?))`
		args = append(args, created, created, s.id(before))
	}
	rows, err := s.db.QueryContext(ctx, s.bind(query+` ORDER BY created_at DESC,job_id DESC LIMIT ?`), append(args, limit)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := make([]ImageJob, 0, limit)
	for rows.Next() {
		job, err := scanImageJobView(rows)
		if err != nil {
			return nil, err
		}
		result = append(result, job)
	}
	return result, rows.Err()
}

func (s *Store) lockImageJob(ctx context.Context, tx *sql.Tx, site, id uuid.UUID) (imageJobRecord, error) {
	return scanImageJob(tx.QueryRowContext(ctx, s.bind(`SELECT `+imageJobColumns+` FROM image_jobs WHERE site_id=? AND job_id=? FOR UPDATE`), s.id(site), s.id(id)))
}

func (s *Store) writeImageJob(ctx context.Context, tx *sql.Tx, record imageJobRecord) error {
	var version any
	if record.VersionID != nil {
		version = s.id(*record.VersionID)
	}
	_, err := tx.ExecContext(ctx, s.bind(`UPDATE image_jobs SET state=?,outcome_code=?,prompt=?,provider_id=?,lease_owner=?,lease_token=?,available_at=?,updated_at=?,version_id=? WHERE site_id=? AND job_id=?`), record.State, record.Code, record.Prompt, record.ProviderID, s.nullableID(record.WorkerID), s.nullableID(record.Token), record.availableAt, record.UpdatedAt, version, s.id(record.SiteID), s.id(record.ID))
	return err
}

// ClaimImageJob never re-dispatches an expired irreversible submission. Only
// this provider's jobs are considered for both expiry cleanup and claiming.
func (s *Store) ClaimImageJob(ctx context.Context, site, worker uuid.UUID, providerFingerprint string) (ImageJobClaim, error) {
	if site == uuid.Nil || worker == uuid.Nil || !downloadDigest(providerFingerprint) {
		return ImageJobClaim{}, ErrInvalid
	}
	var result ImageJobClaim
	found := false
	err := s.runWrite(ctx, func(tx *sql.Tx) error {
		found = false
		now, err := s.outboxNow(ctx, tx)
		if err != nil {
			return err
		}
		// Unknown submissions are quarantined, including cancellation requested
		// before a provider identity could be durably recorded.
		if _, err = tx.ExecContext(ctx, s.bind(`UPDATE image_jobs SET state='uncertain',outcome_code='submission_expired',prompt='',lease_owner=NULL,lease_token=NULL,updated_at=?
			WHERE site_id=? AND provider_fingerprint=? AND available_at<=? AND (state='submitting' OR (state='cancel_requested' AND provider_id=''))`), now, s.id(site), providerFingerprint, now); err != nil {
			return err
		}
		record, err := scanImageJob(tx.QueryRowContext(ctx, s.bind(`SELECT `+imageJobColumns+` FROM image_jobs WHERE site_id=? AND provider_fingerprint=? AND available_at<=?
			AND (state IN ('queued','leased','running') OR (state='cancel_requested' AND provider_id<>'')) ORDER BY available_at,job_id LIMIT 1 FOR UPDATE SKIP LOCKED`), s.id(site), providerFingerprint, now))
		if errors.Is(err, ErrNotFound) {
			return nil
		}
		if err != nil {
			return err
		}
		token, err := uuid.NewRandom()
		if err != nil {
			return err
		}
		record.Token, record.WorkerID = token, worker
		record.availableAt = now.Add(imageJobLease)
		record.UpdatedAt = now
		if record.State == "queued" || record.State == "leased" {
			record.State = "leased"
		}
		if err = s.writeImageJob(ctx, tx, record); err != nil {
			return err
		}
		result = record.ImageJobClaim
		found = true
		return nil
	})
	if err == nil && !found {
		err = ErrNotFound
	}
	return result, err
}

func validImageJobClaim(record imageJobRecord, claim ImageJobClaim, now time.Time) bool {
	return claim.Token != uuid.Nil && record.Token == claim.Token && record.WorkerID == claim.WorkerID && record.ActorID == claim.ActorID && record.ProviderFingerprint == claim.ProviderFingerprint && record.availableAt.After(now)
}

// BeginImageJobSubmission is the irreversible boundary. Losing the response
// after this commits must never cause a blind second provider submission.
func (s *Store) BeginImageJobSubmission(ctx context.Context, claim ImageJobClaim) (ImageJob, error) {
	var result ImageJob
	forbidden := false
	err := s.runWrite(ctx, func(tx *sql.Tx) error {
		forbidden = false
		grantErr := s.imageJobOperator(ctx, tx, claim.SiteID, claim.ActorID)
		if grantErr != nil && !errors.Is(grantErr, ErrImageJobForbidden) {
			return grantErr
		}
		record, err := s.lockImageJob(ctx, tx, claim.SiteID, claim.ID)
		if err != nil {
			return err
		}
		now, err := s.outboxNow(ctx, tx)
		if err != nil {
			return err
		}
		if record.State != "leased" || !validImageJobClaim(record, claim, now) {
			return ErrConflict
		}
		record.UpdatedAt = now
		if grantErr != nil {
			record.State, record.Code, record.Prompt = "failed", "actor_forbidden", ""
			record.Token, record.WorkerID = uuid.Nil, uuid.Nil
			forbidden = true
		} else {
			record.State = "submitting"
		}
		if err = s.writeImageJob(ctx, tx, record); err != nil {
			return err
		}
		result = record.ImageJob
		return nil
	})
	if err == nil && forbidden {
		err = ErrImageJobForbidden
	}
	return result, err
}

func (s *Store) changeImageJobClaim(ctx context.Context, claim ImageJobClaim, change func(*sql.Tx, *imageJobRecord, time.Time) error) (ImageJob, error) {
	var result ImageJob
	err := s.runWrite(ctx, func(tx *sql.Tx) error {
		record, err := s.lockImageJob(ctx, tx, claim.SiteID, claim.ID)
		if err != nil {
			return err
		}
		now, err := s.outboxNow(ctx, tx)
		if err != nil {
			return err
		}
		if !validImageJobClaim(record, claim, now) {
			return ErrConflict
		}
		if err = change(tx, &record, now); err != nil {
			return err
		}
		record.UpdatedAt = now
		if err = s.writeImageJob(ctx, tx, record); err != nil {
			return err
		}
		result = record.ImageJob
		return nil
	})
	return result, err
}

// AcceptImageJobSubmission clears the prompt and preserves a concurrent cancel.
func (s *Store) AcceptImageJobSubmission(ctx context.Context, claim ImageJobClaim, providerID string) (ImageJob, error) {
	if !mailLine(providerID, 128) {
		return ImageJob{}, ErrInvalid
	}
	return s.changeImageJobClaim(ctx, claim, func(_ *sql.Tx, record *imageJobRecord, now time.Time) error {
		if record.State != "submitting" && !(record.State == "cancel_requested" && record.ProviderID == "") {
			return ErrConflict
		}
		record.ProviderID, record.Prompt = providerID, ""
		if record.State == "submitting" {
			record.State = "running"
		}
		record.Token, record.WorkerID = uuid.Nil, uuid.Nil
		record.availableAt = now
		return nil
	})
}

// RetryImageJob releases a known provider operation for a safe later poll or
// cancellation attempt; an unacknowledged submission can never take this path.
func (s *Store) RetryImageJob(ctx context.Context, claim ImageJobClaim, code string, delay time.Duration) (ImageJob, error) {
	if !imageJobCode.MatchString(code) || delay < 0 || delay > time.Hour {
		return ImageJob{}, ErrInvalid
	}
	return s.changeImageJobClaim(ctx, claim, func(_ *sql.Tx, record *imageJobRecord, now time.Time) error {
		if (record.State != "running" && record.State != "cancel_requested") || record.ProviderID == "" {
			return ErrConflict
		}
		record.Code = code
		record.Token, record.WorkerID = uuid.Nil, uuid.Nil
		record.availableAt = now.Add(delay)
		return nil
	})
}

// FinishImageJob records a definitive failure/cancellation or uncertainty for
// a leased attempt. Polling a missing provider job may become uncertain.
func (s *Store) FinishImageJob(ctx context.Context, claim ImageJobClaim, state, code string) (ImageJob, error) {
	if (state != "failed" && state != "uncertain" && state != "cancelled") || !imageJobCode.MatchString(code) {
		return ImageJob{}, ErrInvalid
	}
	return s.changeImageJobClaim(ctx, claim, func(_ *sql.Tx, record *imageJobRecord, _ time.Time) error {
		if record.State != "leased" && record.State != "submitting" && record.State != "running" && record.State != "cancel_requested" {
			return ErrConflict
		}
		if state == "cancelled" && ((record.State != "cancel_requested" && record.State != "running") || record.ProviderID == "") {
			return ErrConflict
		}
		record.State, record.Code, record.Prompt = state, code, ""
		record.Token, record.WorkerID = uuid.Nil, uuid.Nil
		return nil
	})
}

// CancelImageJob distinguishes known provider cancellation from abandoning an
// uncertain result. No cancellation refunds the already reserved daily slot.
func (s *Store) CancelImageJob(ctx context.Context, site, actor, id uuid.UUID) (ImageJob, error) {
	if site == uuid.Nil || actor == uuid.Nil || id == uuid.Nil {
		return ImageJob{}, ErrInvalid
	}
	var result ImageJob
	err := s.runWrite(ctx, func(tx *sql.Tx) error {
		if err := s.imageJobOperator(ctx, tx, site, actor); err != nil {
			return err
		}
		record, err := s.lockImageJob(ctx, tx, site, id)
		if err != nil {
			return err
		}
		now, err := s.outboxNow(ctx, tx)
		if err != nil {
			return err
		}
		switch record.State {
		case "queued", "leased":
			record.State, record.Code = "cancelled", "cancelled_before_submit"
			record.Token, record.WorkerID = uuid.Nil, uuid.Nil
		case "submitting":
			record.State, record.Code = "cancel_requested", "cancel_during_submit"
		case "running":
			record.State, record.Code = "cancel_requested", "cancel_requested"
			record.Token, record.WorkerID = uuid.Nil, uuid.Nil
			record.availableAt = now
		case "uncertain":
			record.State, record.Code = "cancelled", "uncertain_abandoned"
			record.Token, record.WorkerID = uuid.Nil, uuid.Nil
		default:
			// Repeating cancellation cannot rewrite a settled receipt or
			// discard an already queued provider cancellation attempt.
			result = record.ImageJob
			return nil
		}
		record.Prompt = ""
		record.UpdatedAt = now
		if err = s.writeImageJob(ctx, tx, record); err != nil {
			return err
		}
		result = record.ImageJob
		return nil
	})
	return result, err
}

// CompleteImageJob atomically binds exactly one immutable private version to
// the completed receipt. Retrying that same completed attempt recovers it.
func (s *Store) CompleteImageJob(ctx context.Context, claim ImageJobClaim, file PrivateFileVersion) (ImageJob, error) {
	if !validPrivateFileVersion(claim.SiteID, file) || file.FileID != uuid.Nil {
		return ImageJob{}, ErrInvalid
	}
	if file.ContentType != "image/png" && file.ContentType != "image/jpeg" && file.ContentType != "image/gif" && file.ContentType != "image/webp" && file.ContentType != "image/avif" {
		return ImageJob{}, ErrInvalid
	}
	var result ImageJob
	err := s.runWrite(ctx, func(tx *sql.Tx) error {
		record, err := s.lockImageJob(ctx, tx, claim.SiteID, claim.ID)
		if err != nil {
			return err
		}
		now, err := s.outboxNow(ctx, tx)
		if err != nil {
			return err
		}
		if !validImageJobClaim(record, claim, now) {
			return ErrConflict
		}
		if record.State == "completed" {
			if record.VersionID == nil {
				return ErrConflict
			}
			var saved PrivateFileVersion
			err = tx.QueryRowContext(ctx, s.bind(`SELECT checksum,byte_length,detected_type,display_name FROM private_file_versions WHERE site_id=? AND version_id=?`), s.id(record.SiteID), s.id(*record.VersionID)).Scan(&saved.Checksum, &saved.Size, &saved.ContentType, &saved.Name)
			if err != nil {
				return err
			}
			if saved.Checksum != file.Checksum || saved.Size != file.Size || saved.ContentType != file.ContentType || saved.Name != file.Name {
				return ErrConflict
			}
			result = record.ImageJob
			return nil
		}
		if record.State != "running" || record.ProviderID == "" {
			return ErrConflict
		}
		version, err := s.newID()
		if err != nil {
			return err
		}
		logical, err := s.newID()
		if err != nil {
			return err
		}
		gardenID, err := s.resolveMediaGardenTx(ctx, tx, record.SiteID, file.GardenID)
		if err != nil {
			return err
		}
		if _, err = tx.ExecContext(ctx, s.bind(`INSERT INTO private_file_versions(site_id,version_id,file_id,checksum,byte_length,detected_type,display_name,created_at,garden_id,all_gardens,uploaded_by) VALUES (?,?,?,?,?,?,?,?,?,?,?)`), s.id(record.SiteID), s.id(version), s.id(logical), file.Checksum, file.Size, file.ContentType, file.Name, now, s.id(gardenID), file.AllGardens, s.nullableID(file.UploadedBy)); err != nil {
			return err
		}
		record.State, record.Code, record.Prompt = "completed", "", ""
		record.VersionID = &version
		record.UpdatedAt = now
		if err = s.writeImageJob(ctx, tx, record); err != nil {
			return err
		}
		result = record.ImageJob
		return nil
	})
	return result, err
}

// HoldRestoredImageJobs suppresses all replay from a point-in-time snapshot,
// including jobs that may have been accepted by a provider after that snapshot.
func (s *Store) HoldRestoredImageJobs(ctx context.Context) error {
	return s.runWrite(ctx, func(tx *sql.Tx) error {
		var phase string
		err := tx.QueryRowContext(ctx, `SELECT phase FROM `+s.restoreTable()+` WHERE singleton=1 FOR UPDATE`).Scan(&phase)
		if errors.Is(err, sql.ErrNoRows) || (err == nil && phase != "restoring") {
			return ErrConflict
		}
		if err != nil {
			return err
		}
		now, err := s.outboxNow(ctx, tx)
		if err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, s.bind(`UPDATE image_jobs SET state='uncertain',outcome_code='restore_snapshot',prompt='',lease_owner=NULL,lease_token=NULL,updated_at=? WHERE state IN ('queued','leased','submitting','running','cancel_requested')`), now)
		return err
	})
}
