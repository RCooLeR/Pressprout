package storage

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/pkg/extension"
)

const (
	MaxBackgroundJobPayloadBytes = 64 << 10
	DefaultBackgroundJobAttempts = 5
	DefaultBackgroundJobTimeout  = 60
)

// BackgroundJob is one durable job row stored across PostgreSQL, MySQL, and MariaDB.
type BackgroundJob struct {
	activation      moduleActivation
	SiteID          uuid.UUID       `json:"site_id"`
	JobID           uuid.UUID       `json:"job_id"`
	Queue           string          `json:"queue"`
	JobType         string          `json:"job_type"`
	ModuleOwner     string          `json:"module_owner,omitempty"`
	State           string          `json:"state"`
	Priority        int             `json:"priority"`
	UniqueKey       string          `json:"unique_key,omitempty"`
	Payload         json.RawMessage `json:"payload,omitempty"`
	PayloadSummary  string          `json:"payload_summary,omitempty"`
	Attempts        int             `json:"attempts"`
	MaxAttempts     int             `json:"max_attempts"`
	TimeoutSeconds  int             `json:"timeout_seconds"`
	AvailableAt     time.Time       `json:"available_at"`
	LeaseOwner      uuid.UUID       `json:"lease_owner,omitzero"`
	LeaseToken      uuid.UUID       `json:"lease_token,omitzero"`
	LeaseExpiresAt  *time.Time      `json:"lease_expires_at,omitempty"`
	TraceID         uuid.UUID       `json:"trace_id,omitzero"`
	LastErrorCode   string          `json:"last_error_code,omitempty"`
	LastErrorDetail string          `json:"last_error_detail,omitempty"`
	CreatedAt       time.Time       `json:"created_at"`
	StartedAt       *time.Time      `json:"started_at,omitempty"`
	FinishedAt      *time.Time      `json:"finished_at,omitempty"`
}

// BackgroundJobAttempt records one worker execution attempt for a BackgroundJob.
type BackgroundJobAttempt struct {
	Attempt     int       `json:"attempt"`
	WorkerID    uuid.UUID `json:"worker_id"`
	StartedAt   time.Time `json:"started_at"`
	FinishedAt  time.Time `json:"finished_at"`
	DurationMS  int64     `json:"duration_ms"`
	Outcome     string    `json:"outcome"`
	ErrorCode   string    `json:"error_code,omitempty"`
	ErrorDetail string    `json:"error_detail,omitempty"`
}

// BackgroundJobDetail combines a job record with its attempt history.
type BackgroundJobDetail struct {
	Job      BackgroundJob          `json:"job"`
	Attempts []BackgroundJobAttempt `json:"attempts"`
}

// BackgroundJobInput defines a new durable job to enqueue.
type BackgroundJobInput struct {
	SiteID         uuid.UUID
	Queue          string
	JobType        string
	ModuleOwner    string
	Priority       int
	UniqueKey      string
	Payload        json.RawMessage
	PayloadSummary string
	MaxAttempts    int
	TimeoutSeconds int
	AvailableAt    time.Time
	TraceID        uuid.UUID
}

// BackgroundJobFilter filters jobs listed in the Horizon desk UI.
type BackgroundJobFilter struct {
	ExactQueue bool
	Queue      string
	State      string
	JobType    string
	Limit      int
}

// QueueSummary summarizes live counts and pause state for one named queue.
type QueueSummary struct {
	Queue             string `json:"queue"`
	Paused            bool   `json:"paused"`
	Ready             int64  `json:"ready"`
	Delayed           int64  `json:"delayed"`
	Leased            int64  `json:"leased"`
	Failed            int64  `json:"failed"`
	Exhausted         int64  `json:"exhausted"`
	HeldRestore       int64  `json:"held_restore,omitempty"`
	Completed24h      int64  `json:"completed_24h"`
	OldestReadyAgeSec int64  `json:"oldest_ready_age_sec"`
}

// ScheduledTask describes a recurring background task managed by the scheduler.
type ScheduledTask struct {
	SiteID          uuid.UUID  `json:"site_id"`
	TaskKey         string     `json:"task_key"`
	ModuleOwner     string     `json:"module_owner,omitempty"`
	JobType         string     `json:"job_type"`
	Queue           string     `json:"queue"`
	IntervalSeconds int        `json:"interval_seconds"`
	MaxAttempts     int        `json:"max_attempts,omitempty"`
	TimeoutSeconds  int        `json:"timeout_seconds,omitempty"`
	Enabled         bool       `json:"enabled"`
	NextRunAt       time.Time  `json:"next_run_at"`
	LastRunAt       *time.Time `json:"last_run_at,omitempty"`
	LastJobID       uuid.UUID  `json:"last_job_id,omitzero"`
	LastOutcome     string     `json:"last_outcome,omitempty"`
}

// WorkerHeartbeat reports one active worker instance's live state.
type WorkerHeartbeat struct {
	WorkerID       uuid.UUID      `json:"worker_id"`
	Hostname       string         `json:"hostname"`
	Queues         map[string]int `json:"queues"`
	ActiveJobs     int            `json:"active_jobs"`
	MaxConcurrency int            `json:"max_concurrency"`
	StartedAt      time.Time      `json:"started_at"`
	LastSeenAt     time.Time      `json:"last_seen_at"`
	BuildVersion   string         `json:"build_version,omitempty"`
}

// QueueOverview powers the Horizon-style Tools › Queue dashboard.
type QueueOverview struct {
	CheckedAt              time.Time         `json:"checked_at"`
	ScheduleCount          int64             `json:"schedule_count"`
	ScheduleNext           string            `json:"schedule_next,omitempty"`
	Queues                 []QueueSummary    `json:"queues"`
	Workers                []WorkerHeartbeat `json:"workers"`
	Schedules              []ScheduledTask   `json:"schedules"`
	PendingMail            int64             `json:"pending_mail"`
	FailedMail             int64             `json:"failed_mail"`
	UnknownMail            int64             `json:"unknown_mail"`
	OutboxReady            int64             `json:"outbox_ready"`
	OutboxFail             int64             `json:"outbox_failed"`
	OutboxPendingDiscovery int64             `json:"outbox_pending_discovery"`
}

func normalizedJobTimeout(seconds int) int {
	if seconds <= 0 {
		return DefaultBackgroundJobTimeout
	}
	return min(seconds, extension.MaxJobTimeoutSeconds)
}

// Timeout bounds persisted seconds before conversion to nanoseconds.
func (job BackgroundJob) Timeout() time.Duration {
	return time.Duration(normalizedJobTimeout(job.TimeoutSeconds)) * time.Second
}

func normalizeJobInput(in BackgroundJobInput, now time.Time) (BackgroundJobInput, error) {
	if in.SiteID == uuid.Nil || strings.TrimSpace(in.JobType) == "" || len(in.JobType) > 128 {
		return in, ErrInvalid
	}
	in.Queue = strings.TrimSpace(in.Queue)
	if in.Queue == "" {
		in.Queue = "default"
	}
	if len(in.Queue) > 64 || len(in.ModuleOwner) > 64 || len(in.UniqueKey) > 128 {
		return in, ErrInvalid
	}
	if len(in.Payload) == 0 {
		in.Payload = json.RawMessage(`{}`)
	}
	if len(in.Payload) > MaxBackgroundJobPayloadBytes || !json.Valid(in.Payload) {
		return in, ErrInvalid
	}
	if len(in.PayloadSummary) > 512 {
		in.PayloadSummary = in.PayloadSummary[:512]
	}
	if in.MaxAttempts <= 0 {
		in.MaxAttempts = DefaultBackgroundJobAttempts
	}
	if in.MaxAttempts > 25 {
		in.MaxAttempts = 25
	}
	in.TimeoutSeconds = normalizedJobTimeout(in.TimeoutSeconds)
	if in.AvailableAt.IsZero() {
		in.AvailableAt = now
	} else {
		in.AvailableAt = in.AvailableAt.UTC()
	}
	return in, nil
}

// EnqueueJob inserts a durable background job, returning an existing active job
// when unique_key matches an already ready/leased job.
func (s *Store) EnqueueJob(ctx context.Context, in BackgroundJobInput) (BackgroundJob, bool, error) {
	var out BackgroundJob
	var created bool
	err := s.runWrite(ctx, func(tx *sql.Tx) error {
		var err error
		out, created, err = s.EnqueueJobTx(ctx, tx, in)
		return err
	})
	return out, created, err
}

// EnqueueJobTx inserts a durable background job inside the caller's transaction.
// When UniqueKey is non-empty, active-job deduplication is enforced atomically
// via the background_job_unique_keys reservation table across all engines.
func (s *Store) EnqueueJobTx(ctx context.Context, tx *sql.Tx, in BackgroundJobInput) (BackgroundJob, bool, error) {
	now, err := s.outboxNow(ctx, tx)
	if err != nil {
		return BackgroundJob{}, false, err
	}
	in, err = normalizeJobInput(in, now)
	if err != nil {
		return BackgroundJob{}, false, err
	}
	jobID := uuid.New()
	_, err = tx.ExecContext(ctx, s.bind(`INSERT INTO background_jobs(
		site_id,job_id,queue,job_type,module_owner,state,priority,unique_key,payload_json,payload_summary,
		attempts,max_attempts,timeout_seconds,available_at,trace_id,created_at
	) VALUES (?,?,?,?,?,'ready',?,?,?,?,0,?,?,?,?,?)`),
		s.id(in.SiteID), s.id(jobID), in.Queue, in.JobType, in.ModuleOwner, in.Priority, in.UniqueKey,
		string(in.Payload), in.PayloadSummary, in.MaxAttempts, in.TimeoutSeconds, in.AvailableAt, s.nullableID(in.TraceID), now)
	if err != nil {
		return BackgroundJob{}, false, err
	}
	if in.UniqueKey != "" {
		acquired, err := s.acquireJobUniqueKeyTx(ctx, tx, in.SiteID, in.Queue, in.JobType, in.UniqueKey, jobID)
		if err != nil {
			return BackgroundJob{}, false, err
		}
		if !acquired {
			// Another concurrent transaction already holds this active unique key.
			// Remove our uncommitted duplicate row and return the winning active job.
			if _, err := tx.ExecContext(ctx, s.bind(`DELETE FROM background_jobs WHERE site_id=? AND job_id=?`),
				s.id(in.SiteID), s.id(jobID)); err != nil {
				return BackgroundJob{}, false, err
			}
			var existingID uuid.UUID
			err := tx.QueryRowContext(ctx, s.bind(`SELECT job_id FROM background_job_unique_keys
				WHERE site_id=? AND queue=? AND job_type=? AND unique_key=?`),
				s.id(in.SiteID), in.Queue, in.JobType, in.UniqueKey).Scan(&existingID)
			if err != nil {
				return BackgroundJob{}, false, err
			}
			job, readErr := s.readJobRow(ctx, tx, in.SiteID, existingID)
			return job, false, readErr
		}
	}
	return BackgroundJob{
		SiteID: in.SiteID, JobID: jobID, Queue: in.Queue, JobType: in.JobType, ModuleOwner: in.ModuleOwner,
		State: "ready", Priority: in.Priority, UniqueKey: in.UniqueKey, Payload: in.Payload,
		PayloadSummary: in.PayloadSummary, MaxAttempts: in.MaxAttempts, TimeoutSeconds: in.TimeoutSeconds,
		AvailableAt: in.AvailableAt, TraceID: in.TraceID, CreatedAt: now,
	}, true, nil
}

func (s *Store) acquireJobUniqueKeyTx(ctx context.Context, tx *sql.Tx, siteID uuid.UUID, queue, jobType, uniqueKey string, jobID uuid.UUID) (bool, error) {
	if uniqueKey == "" {
		return true, nil
	}
	var q string
	if s.engine == PostgreSQL {
		q = `INSERT INTO background_job_unique_keys(site_id,queue,job_type,unique_key,job_id)
			VALUES (?,?,?,?,?) ON CONFLICT(site_id,queue,job_type,unique_key) DO NOTHING`
	} else {
		q = `INSERT IGNORE INTO background_job_unique_keys(site_id,queue,job_type,unique_key,job_id)
			VALUES (?,?,?,?,?)`
	}
	res, err := tx.ExecContext(ctx, s.bind(q), s.id(siteID), queue, jobType, uniqueKey, s.id(jobID))
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return false, err
	}
	return n > 0, nil
}

func (s *Store) releaseJobUniqueKeyTx(ctx context.Context, tx *sql.Tx, siteID, jobID uuid.UUID) error {
	_, err := tx.ExecContext(ctx, s.bind(`DELETE FROM background_job_unique_keys WHERE site_id=? AND job_id=?`),
		s.id(siteID), s.id(jobID))
	return err
}

func (s *Store) nextAttemptNumberTx(ctx context.Context, tx *sql.Tx, siteID, jobID uuid.UUID) (int, error) {
	var maxAttempt int
	err := tx.QueryRowContext(ctx, s.bind(`SELECT COALESCE(MAX(attempt), 0) FROM background_job_attempts WHERE site_id=? AND job_id=?`),
		s.id(siteID), s.id(jobID)).Scan(&maxAttempt)
	if err != nil {
		return 0, err
	}
	return maxAttempt + 1, nil
}

// ClaimBackgroundJob leases the highest-priority due job on queue using FOR UPDATE SKIP LOCKED.
func (s *Store) ClaimBackgroundJob(ctx context.Context, siteID, workerID uuid.UUID, queue string, lease time.Duration) (BackgroundJob, error) {
	if siteID == uuid.Nil || workerID == uuid.Nil || queue == "" {
		return BackgroundJob{}, ErrInvalid
	}
	if lease <= 0 {
		lease = time.Minute
	}
	for {
		var claimed BackgroundJob
		exhaustedExpired := false
		err := s.runWrite(ctx, func(tx *sql.Tx) error {
			var paused bool
			err := tx.QueryRowContext(ctx, s.bind(`SELECT paused FROM queue_controls WHERE site_id=? AND queue=?`),
				s.id(siteID), queue).Scan(&paused)
			if err == nil && paused {
				return ErrNotFound
			} else if err != nil && !errors.Is(err, sql.ErrNoRows) {
				return err
			}

			now, err := s.outboxNow(ctx, tx)
			if err != nil {
				return err
			}
			var jobID uuid.UUID
			err = tx.QueryRowContext(ctx, s.bind(`SELECT job_id FROM background_jobs
				WHERE site_id=? AND queue=?
				  AND ((state='ready' AND available_at<=?) OR (state='leased' AND lease_expires_at<=?))
				ORDER BY priority DESC, available_at ASC, created_at ASC
				LIMIT 1 FOR UPDATE SKIP LOCKED`),
				s.id(siteID), queue, now, now).Scan(&jobID)
			if errors.Is(err, sql.ErrNoRows) {
				return ErrNotFound
			}
			if err != nil {
				return err
			}
			job, err := s.readJobRow(ctx, tx, siteID, jobID)
			if err != nil {
				return err
			}
			if job.State == "leased" {
				outcome, code, detail := "failed", "lease_expired", "lease expired before settlement"
				if job.Attempts >= job.MaxAttempts {
					outcome, code, detail = "exhausted", "lease_exhausted", "final lease expired before settlement"
				}
				attemptNo, err := s.nextAttemptNumberTx(ctx, tx, siteID, jobID)
				if err != nil {
					return err
				}
				attemptWorker := job.LeaseOwner
				if attemptWorker == uuid.Nil {
					attemptWorker = workerID
				}
				startedAt := now
				if job.StartedAt != nil {
					startedAt = *job.StartedAt
				}
				if _, err := tx.ExecContext(ctx, s.bind(`INSERT INTO background_job_attempts(
					site_id,job_id,attempt,worker_id,started_at,finished_at,duration_ms,outcome,error_code,error_detail
				) VALUES (?,?,?,?,?,?,?,?,?,?)`),
					s.id(siteID), s.id(jobID), attemptNo, s.id(attemptWorker), startedAt.UTC(), now, max(0, now.Sub(startedAt).Milliseconds()), outcome, code, detail); err != nil {
					return err
				}
			}
			if job.Attempts >= job.MaxAttempts {
				_, err = tx.ExecContext(ctx, s.bind(`UPDATE background_jobs SET state='exhausted',lease_owner=NULL,lease_token=NULL,lease_expires_at=NULL,
					last_error_code='lease_exhausted',finished_at=? WHERE site_id=? AND job_id=?`),
					now, s.id(siteID), s.id(jobID))
				if err != nil {
					return err
				}
				if err := s.releaseJobUniqueKeyTx(ctx, tx, siteID, jobID); err != nil {
					return err
				}
				// Commit exhaustion cleanly so this row never blocks the queue again,
				// then continue claiming the next ready job.
				exhaustedExpired = true
				return nil
			}
			token := uuid.New()
			expires := now.Add(lease)
			job.State = "leased"
			job.Attempts++
			job.LeaseOwner = workerID
			job.LeaseToken = token
			job.LeaseExpiresAt = &expires
			job.StartedAt = &now
			_, err = tx.ExecContext(ctx, s.bind(`UPDATE background_jobs SET state='leased',attempts=?,lease_owner=?,lease_token=?,
				lease_expires_at=?,started_at=? WHERE site_id=? AND job_id=?`),
				job.Attempts, s.id(workerID), s.id(token), expires, now, s.id(siteID), s.id(jobID))
			if err != nil {
				return err
			}
			claimed = job
			return nil
		})
		if err != nil {
			return BackgroundJob{}, err
		}
		if exhaustedExpired {
			continue
		}
		return claimed, nil
	}
}

// RenewBackgroundJobLease extends lease_expires_at while the caller holds leaseToken.
func (s *Store) RenewBackgroundJobLease(ctx context.Context, siteID, jobID, leaseToken uuid.UUID, lease time.Duration) error {
	return s.runWrite(ctx, func(tx *sql.Tx) error {
		now, err := s.outboxNow(ctx, tx)
		if err != nil {
			return err
		}
		res, err := tx.ExecContext(ctx, s.bind(`UPDATE background_jobs SET lease_expires_at=?
			WHERE site_id=? AND job_id=? AND state='leased' AND lease_token=?`),
			now.Add(lease), s.id(siteID), s.id(jobID), s.id(leaseToken))
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return ErrConflict
		}
		return nil
	})
}

// PinModuleJob binds a run to the installed activation before dispatch.
func (s *Store) PinModuleJob(ctx context.Context, job *BackgroundJob, pkg ModulePackage) error {
	if !validModulePackage(pkg) || (job.ModuleOwner != "" && job.ModuleOwner != pkg.ID) {
		return ErrModuleDisabled
	}
	state, err := s.installedModuleState(ctx, s.db, pkg.ID, "")
	if errors.Is(err, ErrNotFound) || err == nil && (!state.Enabled || state.ModulePackage != pkg) {
		return ErrModuleDisabled
	}
	if err == nil {
		job.activation = moduleActivation{owner: pkg.ID, generation: state.Generation}
	}
	return err
}

// CompleteBackgroundJob marks a leased job completed and records the attempt row.
func (s *Store) CompleteBackgroundJob(ctx context.Context, job BackgroundJob, startedAt time.Time, durationMS int64) error {
	return s.CompleteBackgroundJobWithWarning(ctx, job, startedAt, durationMS, "", "")
}

// CompleteBackgroundJobWithWarning completes a job whose effect happened and
// keeps on its attempt what an operator still needs to know.
func (s *Store) CompleteBackgroundJobWithWarning(ctx context.Context, job BackgroundJob, startedAt time.Time, durationMS int64, code, detail string) error {
	return s.settleBackgroundJob(ctx, job, startedAt, durationMS, func(tx *sql.Tx, now time.Time) error {
		res, err := tx.ExecContext(ctx, s.bind(`UPDATE background_jobs SET state='completed',lease_owner=NULL,lease_token=NULL,
			lease_expires_at=NULL,last_error_code='',last_error_detail='',finished_at=?
			WHERE site_id=? AND job_id=? AND state='leased' AND lease_token=?`),
			now, s.id(job.SiteID), s.id(job.JobID), s.id(job.LeaseToken))
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return ErrConflict
		}
		if err := s.releaseJobUniqueKeyTx(ctx, tx, job.SiteID, job.JobID); err != nil {
			return err
		}
		attemptNo, err := s.nextAttemptNumberTx(ctx, tx, job.SiteID, job.JobID)
		if err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, s.bind(`INSERT INTO background_job_attempts(
			site_id,job_id,attempt,worker_id,started_at,finished_at,duration_ms,outcome,error_code,error_detail
		) VALUES (?,?,?,?,?,?,?,'completed',?,?)`),
			s.id(job.SiteID), s.id(job.JobID), attemptNo, s.id(job.LeaseOwner), startedAt.UTC(), now, durationMS, code, detail)
		return err
	})
}

// FailBackgroundJob records a failed attempt and either schedules a backoff retry or exhausts the job.
func (s *Store) FailBackgroundJob(ctx context.Context, job BackgroundJob, startedAt time.Time, durationMS int64, code, detail string) error {
	if len(code) > 64 {
		code = code[:64]
	}
	if len(detail) > 512 {
		detail = detail[:512]
	}
	return s.settleBackgroundJob(ctx, job, startedAt, durationMS, func(tx *sql.Tx, now time.Time) error {
		return s.failJobTx(ctx, tx, job, startedAt, durationMS, now, code, detail)
	})
}

func (s *Store) settleBackgroundJob(ctx context.Context, job BackgroundJob, startedAt time.Time, durationMS int64, settle func(*sql.Tx, time.Time) error) error {
	return s.runWrite(ctx, func(tx *sql.Tx) error {
		now, err := s.outboxNow(ctx, tx)
		if err != nil {
			return err
		}
		if job.activation.owner != "" {
			_, err := s.requireModuleEnabled(ctx, tx, job.activation.owner, job.activation)
			if errors.Is(err, ErrModuleDisabled) {
				// External effects may have happened. Require manual reconciliation.
				return s.failJobTx(ctx, tx, job, startedAt, durationMS, now, "module_activation_changed", "Reconcile external effects before retrying")
			}
			if err != nil {
				return err
			}
		}
		return settle(tx, now)
	})
}

func (s *Store) failJobTx(ctx context.Context, tx *sql.Tx, job BackgroundJob, startedAt time.Time, durationMS int64, now time.Time, code, detail string) error {
	nextState := "ready"
	backoffSec := math.Min(1800, 5*math.Pow(2, float64(max(0, job.Attempts-1))))
	nextAvail := now.Add(time.Duration(backoffSec) * time.Second)
	var finished any = nil
	outcome := "failed"
	if job.Attempts >= job.MaxAttempts || code == "module_activation_changed" {
		nextState = "exhausted"
		outcome = "exhausted"
		finished = now
	}
	res, err := tx.ExecContext(ctx, s.bind(`UPDATE background_jobs SET state=?,available_at=?,lease_owner=NULL,lease_token=NULL,
			lease_expires_at=NULL,last_error_code=?,last_error_detail=?,finished_at=?
			WHERE site_id=? AND job_id=? AND state='leased' AND lease_token=?`),
		nextState, nextAvail, code, detail, finished, s.id(job.SiteID), s.id(job.JobID), s.id(job.LeaseToken))
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrConflict
	}
	if nextState == "exhausted" {
		if err := s.releaseJobUniqueKeyTx(ctx, tx, job.SiteID, job.JobID); err != nil {
			return err
		}
	}
	attemptNo, err := s.nextAttemptNumberTx(ctx, tx, job.SiteID, job.JobID)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, s.bind(`INSERT INTO background_job_attempts(
			site_id,job_id,attempt,worker_id,started_at,finished_at,duration_ms,outcome,error_code,error_detail
		) VALUES (?,?,?,?,?,?,?,?,?,?)`),
		s.id(job.SiteID), s.id(job.JobID), attemptNo, s.id(job.LeaseOwner), startedAt.UTC(), now, durationMS, outcome, code, detail)
	return err
}

// ReleaseDisabledJobClaim surrenders a lease when a job's owning module is deactivated.
func (s *Store) ReleaseDisabledJobClaim(ctx context.Context, job BackgroundJob) error {
	return s.runWrite(ctx, func(tx *sql.Tx) error {
		now, err := s.outboxNow(ctx, tx)
		if err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, s.bind(`UPDATE background_jobs SET state='ready',attempts=GREATEST(attempts-1,0),
			available_at=?,lease_owner=NULL,lease_token=NULL,lease_expires_at=NULL
			WHERE site_id=? AND job_id=? AND state='leased' AND lease_token=?`),
			now.Add(15*time.Second), s.id(job.SiteID), s.id(job.JobID), s.id(job.LeaseToken))
		return err
	})
}

func (s *Store) readJobRow(ctx context.Context, q rowQueryer, siteID, jobID uuid.UUID) (BackgroundJob, error) {
	var j BackgroundJob
	var payload string
	var leaseOwner, leaseToken, traceID uuid.NullUUID
	var leaseExp, started, finished sql.NullTime
	err := q.QueryRowContext(ctx, s.bind(`SELECT site_id,job_id,queue,job_type,module_owner,state,priority,unique_key,
		payload_json,payload_summary,attempts,max_attempts,timeout_seconds,available_at,lease_owner,lease_token,
		lease_expires_at,trace_id,last_error_code,last_error_detail,created_at,started_at,finished_at
		FROM background_jobs WHERE site_id=? AND job_id=?`), s.id(siteID), s.id(jobID)).Scan(
		&j.SiteID, &j.JobID, &j.Queue, &j.JobType, &j.ModuleOwner, &j.State, &j.Priority, &j.UniqueKey,
		&payload, &j.PayloadSummary, &j.Attempts, &j.MaxAttempts, &j.TimeoutSeconds, &j.AvailableAt,
		&leaseOwner, &leaseToken, &leaseExp, &traceID, &j.LastErrorCode, &j.LastErrorDetail,
		&j.CreatedAt, &started, &finished)
	if errors.Is(err, sql.ErrNoRows) {
		return BackgroundJob{}, ErrNotFound
	}
	if err != nil {
		return BackgroundJob{}, err
	}
	j.Payload = json.RawMessage(payload)
	if leaseOwner.Valid {
		j.LeaseOwner = leaseOwner.UUID
	}
	if leaseToken.Valid {
		j.LeaseToken = leaseToken.UUID
	}
	if leaseExp.Valid {
		t := leaseExp.Time.UTC()
		j.LeaseExpiresAt = &t
	}
	if traceID.Valid {
		j.TraceID = traceID.UUID
	}
	if started.Valid {
		t := started.Time.UTC()
		j.StartedAt = &t
	}
	if finished.Valid {
		t := finished.Time.UTC()
		j.FinishedAt = &t
	}
	return j, nil
}

// ListBackgroundJobs lists jobs newest-first for the Horizon desk screen.
func (s *Store) ListBackgroundJobs(ctx context.Context, siteID uuid.UUID, f BackgroundJobFilter) ([]BackgroundJob, error) {
	page, err := s.BackgroundJobsPage(ctx, siteID, f, "")
	return page.Items, err
}

func (s *Store) BackgroundJobsPage(ctx context.Context, siteID uuid.UUID, f BackgroundJobFilter, before string) (HistoryPage[BackgroundJob], error) {
	page := HistoryPage[BackgroundJob]{Items: []BackgroundJob{}}
	limit := f.Limit
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	var conds []string
	args := []any{s.id(siteID)}
	conds = append(conds, "site_id=?")
	if f.ExactQueue && f.Queue == "" {
		return page, ErrInvalid
	}
	if f.Queue != "" && (f.ExactQueue || f.Queue != "all") {
		conds = append(conds, "queue=?")
		args = append(args, f.Queue)
	}
	if f.State != "" && f.State != "all" {
		conds = append(conds, "state=?")
		args = append(args, f.State)
	}
	if f.JobType != "" {
		conds = append(conds, "job_type=?")
		args = append(args, f.JobType)
	}
	if before != "" {
		at, id, err := parseHistoryCursor(before)
		if err != nil {
			return page, err
		}
		conds = append(conds, "(created_at<? OR (created_at=? AND job_id<?))")
		args = append(args, at, at, s.id(id))
	}
	args = append(args, limit+1)
	rows, err := s.db.QueryContext(ctx, s.bind(`SELECT site_id,job_id,queue,job_type,module_owner,state,priority,unique_key,
		payload_summary,attempts,max_attempts,timeout_seconds,available_at,lease_owner,lease_expires_at,
		trace_id,last_error_code,last_error_detail,created_at,started_at,finished_at
		FROM background_jobs WHERE `+strings.Join(conds, " AND ")+` ORDER BY created_at DESC,job_id DESC LIMIT ?`), args...)
	if err != nil {
		return page, err
	}
	defer rows.Close()
	for rows.Next() {
		var j BackgroundJob
		var leaseOwner, traceID uuid.NullUUID
		var leaseExp, started, finished sql.NullTime
		if err := rows.Scan(&j.SiteID, &j.JobID, &j.Queue, &j.JobType, &j.ModuleOwner, &j.State, &j.Priority, &j.UniqueKey,
			&j.PayloadSummary, &j.Attempts, &j.MaxAttempts, &j.TimeoutSeconds, &j.AvailableAt,
			&leaseOwner, &leaseExp, &traceID, &j.LastErrorCode, &j.LastErrorDetail, &j.CreatedAt, &started, &finished); err != nil {
			return page, err
		}
		if leaseOwner.Valid {
			j.LeaseOwner = leaseOwner.UUID
		}
		if leaseExp.Valid {
			t := leaseExp.Time.UTC()
			j.LeaseExpiresAt = &t
		}
		if traceID.Valid {
			j.TraceID = traceID.UUID
		}
		if started.Valid {
			t := started.Time.UTC()
			j.StartedAt = &t
		}
		if finished.Valid {
			t := finished.Time.UTC()
			j.FinishedAt = &t
		}
		page.Items = append(page.Items, j)
	}
	if len(page.Items) > limit {
		page.Items = page.Items[:limit]
		last := page.Items[limit-1]
		page.Next = historyCursor(last.CreatedAt, last.JobID)
	}
	return page, rows.Err()
}

// GetBackgroundJobDetail returns one job plus its recorded execution attempts.
func (s *Store) GetBackgroundJobDetail(ctx context.Context, siteID, jobID uuid.UUID) (BackgroundJobDetail, error) {
	job, err := s.readJobRow(ctx, s.db, siteID, jobID)
	if err != nil {
		return BackgroundJobDetail{}, err
	}
	rows, err := s.db.QueryContext(ctx, s.bind(`SELECT attempt,worker_id,started_at,finished_at,duration_ms,outcome,error_code,error_detail
		FROM background_job_attempts WHERE site_id=? AND job_id=? ORDER BY attempt DESC LIMIT 50`), s.id(siteID), s.id(jobID))
	if err != nil {
		return BackgroundJobDetail{}, err
	}
	defer rows.Close()
	attempts := []BackgroundJobAttempt{}
	for rows.Next() {
		var a BackgroundJobAttempt
		if err := rows.Scan(&a.Attempt, &a.WorkerID, &a.StartedAt, &a.FinishedAt, &a.DurationMS, &a.Outcome, &a.ErrorCode, &a.ErrorDetail); err != nil {
			return BackgroundJobDetail{}, err
		}
		attempts = append(attempts, a)
	}
	return BackgroundJobDetail{Job: job, Attempts: attempts}, rows.Err()
}

// RetryBackgroundJob resets a failed, exhausted, canceled, or held_restore job
// back to ready while preserving historical attempt identities.
func (s *Store) RetryBackgroundJob(ctx context.Context, siteID, jobID uuid.UUID) error {
	return s.runWrite(ctx, func(tx *sql.Tx) error {
		now, err := s.outboxNow(ctx, tx)
		if err != nil {
			return err
		}
		var queue, jobType, uniqueKey, state string
		err = tx.QueryRowContext(ctx, s.bind(`SELECT queue,job_type,unique_key,state FROM background_jobs
			WHERE site_id=? AND job_id=? FOR UPDATE`), s.id(siteID), s.id(jobID)).Scan(&queue, &jobType, &uniqueKey, &state)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		switch state {
		case "failed", "exhausted", "canceled", "held_restore":
		default:
			return ErrNotFound
		}
		if uniqueKey != "" {
			acquired, err := s.acquireJobUniqueKeyTx(ctx, tx, siteID, queue, jobType, uniqueKey, jobID)
			if err != nil {
				return err
			}
			if !acquired {
				return ErrConflict
			}
		}
		_, err = tx.ExecContext(ctx, s.bind(`UPDATE background_jobs SET state='ready',attempts=0,available_at=?,
			lease_owner=NULL,lease_token=NULL,lease_expires_at=NULL,finished_at=NULL
			WHERE site_id=? AND job_id=?`),
			now, s.id(siteID), s.id(jobID))
		return err
	})
}

// RetryFailedBackgroundJobs retries all failed/exhausted jobs (optionally filtered by queue),
// skipping any job whose unique key is currently held by an active job.
func (s *Store) RetryFailedBackgroundJobs(ctx context.Context, siteID uuid.UUID, queue string, exactQueue bool) (int64, int64, error) {
	if exactQueue && queue == "" {
		return 0, 0, ErrInvalid
	}
	var count, skipped int64
	err := s.runWrite(ctx, func(tx *sql.Tx) error {
		now, err := s.outboxNow(ctx, tx)
		if err != nil {
			return err
		}
		count, skipped = 0, 0
		sel := `SELECT job_id,queue,job_type,unique_key,last_error_code FROM background_jobs
			WHERE site_id=? AND state IN ('failed','exhausted')`
		args := []any{s.id(siteID)}
		if queue != "" && (exactQueue || queue != "all") {
			sel += " AND queue=?"
			args = append(args, queue)
		}
		sel += " FOR UPDATE"
		rows, err := tx.QueryContext(ctx, s.bind(sel), args...)
		if err != nil {
			return err
		}
		type retryTarget struct {
			id        uuid.UUID
			queue     string
			jobType   string
			uniqueKey string
		}
		var targets []retryTarget
		for rows.Next() {
			var t retryTarget
			var code string
			if err := rows.Scan(&t.id, &t.queue, &t.jobType, &t.uniqueKey, &code); err != nil {
				rows.Close()
				return err
			}
			if code == "module_activation_changed" {
				skipped++
				continue
			}
			targets = append(targets, t)
		}
		if err := errors.Join(rows.Err(), rows.Close()); err != nil {
			return err
		}
		for _, t := range targets {
			if t.uniqueKey != "" {
				acquired, err := s.acquireJobUniqueKeyTx(ctx, tx, siteID, t.queue, t.jobType, t.uniqueKey, t.id)
				if err != nil {
					return err
				}
				if !acquired {
					skipped++
					continue
				}
			}
			if _, err := tx.ExecContext(ctx, s.bind(`UPDATE background_jobs SET state='ready',attempts=0,available_at=?,
				lease_owner=NULL,lease_token=NULL,lease_expires_at=NULL,finished_at=NULL
				WHERE site_id=? AND job_id=?`), now, s.id(siteID), s.id(t.id)); err != nil {
				return err
			}
			count++
		}
		return nil
	})
	return count, skipped, err
}

// CancelBackgroundJob cancels a pending job before execution.
func (s *Store) CancelBackgroundJob(ctx context.Context, siteID, jobID uuid.UUID) error {
	return s.runWrite(ctx, func(tx *sql.Tx) error {
		now, err := s.outboxNow(ctx, tx)
		if err != nil {
			return err
		}
		res, err := tx.ExecContext(ctx, s.bind(`UPDATE background_jobs SET state='canceled',finished_at=?
			WHERE site_id=? AND job_id=? AND state IN ('ready','failed','exhausted','held_restore')`),
			now, s.id(siteID), s.id(jobID))
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return ErrNotFound
		}
		return s.releaseJobUniqueKeyTx(ctx, tx, siteID, jobID)
	})
}

// HoldRestoredBackgroundJobs quarantines ready or leased background jobs from a
// restored snapshot into held_restore and pauses recurring schedules so restored
// installations never automatically replay side effects before operator review.
func (s *Store) HoldRestoredBackgroundJobs(ctx context.Context) error {
	return s.runWrite(ctx, func(tx *sql.Tx) error {
		now, err := s.outboxNow(ctx, tx)
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, s.bind(`DELETE FROM background_job_unique_keys`)); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, s.bind(`UPDATE background_jobs
			SET state='held_restore',lease_owner=NULL,lease_token=NULL,lease_expires_at=NULL,
			    last_error_code='held_restore',last_error_detail='Held after restore; review and retry or cancel explicitly.'
			WHERE state IN ('ready','leased')`)); err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, s.bind(`UPDATE scheduled_tasks SET enabled=FALSE,updated_at=? WHERE enabled=TRUE`), now)
		return err
	})
}

// PurgeBackgroundJobs deletes settled (completed/canceled) jobs older than cutoff.
func (s *Store) PurgeBackgroundJobs(ctx context.Context, siteID uuid.UUID, olderThan time.Duration) (int64, error) {
	var deleted int64
	err := s.runWrite(ctx, func(tx *sql.Tx) error {
		now, err := s.outboxNow(ctx, tx)
		if err != nil {
			return err
		}
		cutoff := now.Add(-olderThan)
		res, err := tx.ExecContext(ctx, s.bind(`DELETE FROM background_jobs
			WHERE site_id=? AND state IN ('completed','canceled') AND finished_at<=?`),
			s.id(siteID), cutoff)
		if err != nil {
			return err
		}
		deleted, _ = res.RowsAffected()
		return nil
	})
	return deleted, err
}

// SetQueuePaused pauses or resumes claiming on a named queue across all workers.
func (s *Store) SetQueuePaused(ctx context.Context, siteID uuid.UUID, queue string, paused bool) error {
	if siteID == uuid.Nil || queue == "" || len(queue) > 64 {
		return ErrInvalid
	}
	return s.runWrite(ctx, func(tx *sql.Tx) error {
		now, err := s.outboxNow(ctx, tx)
		if err != nil {
			return err
		}
		q := `INSERT INTO queue_controls(site_id,queue,paused,updated_at) VALUES (?,?,?,?)`
		if s.engine == PostgreSQL {
			q += ` ON CONFLICT(site_id,queue) DO UPDATE SET paused=EXCLUDED.paused,updated_at=EXCLUDED.updated_at`
		} else {
			q += ` ON DUPLICATE KEY UPDATE paused=VALUES(paused),updated_at=VALUES(updated_at)`
		}
		_, err = tx.ExecContext(ctx, s.bind(q), s.id(siteID), queue, paused, now)
		return err
	})
}

// UpsertScheduledTask registers or refreshes a recurring task definition.
func (s *Store) UpsertScheduledTask(ctx context.Context, task ScheduledTask) error {
	return s.runWrite(ctx, func(tx *sql.Tx) error {
		return s.upsertScheduledTask(ctx, tx, task)
	})
}

// ReconcileModuleSchedules refreshes one installed release atomically. The
// upsert preserves operator pauses and the due time of retained tasks.
func (s *Store) ReconcileModuleSchedules(ctx context.Context, siteID uuid.UUID, pkg ModulePackage, tasks []ScheduledTask) error {
	if siteID == uuid.Nil || !validModulePackage(pkg) {
		return ErrInvalid
	}
	return s.runWrite(ctx, func(tx *sql.Tx) error {
		state, err := s.installedModuleState(ctx, tx, pkg.ID, " FOR UPDATE")
		if errors.Is(err, ErrNotFound) {
			return nil
		}
		if err != nil {
			return err
		}
		if state.ModulePackage != pkg {
			if state.Enabled {
				return ErrModulePackageMismatch
			}
			return nil
		}
		now, err := s.outboxNow(ctx, tx)
		if err != nil {
			return err
		}
		q := "UPDATE scheduled_tasks SET enabled=FALSE,updated_at=? WHERE site_id=? AND module_owner=? AND enabled=TRUE"
		args := []any{now, s.id(siteID), pkg.ID}
		if len(tasks) > 0 {
			q += " AND task_key NOT IN (" + placeholders(len(tasks)) + ")"
		}
		for _, task := range tasks {
			if task.ModuleOwner != pkg.ID || task.SiteID != siteID {
				return ErrInvalid
			}
			if err := s.upsertScheduledTask(ctx, tx, task); err != nil {
				return fmt.Errorf("schedule %s: %w", task.TaskKey, err)
			}
			args = append(args, task.TaskKey)
		}
		_, err = tx.ExecContext(ctx, s.bind(q), args...)
		return err
	})
}

func (task ScheduledTask) interval() (time.Duration, error) {
	// Internal tasks historically support shorter intervals than modules.
	minimum := 10
	if task.ModuleOwner != "" {
		minimum = extension.MinScheduleIntervalSeconds
	}
	if task.IntervalSeconds < minimum || task.IntervalSeconds > extension.MaxScheduleIntervalSeconds {
		return 0, fmt.Errorf("%w: interval_seconds must be between %d and %d", ErrInvalid, minimum, extension.MaxScheduleIntervalSeconds)
	}
	return time.Duration(task.IntervalSeconds) * time.Second, nil
}

func (s *Store) upsertScheduledTask(ctx context.Context, tx *sql.Tx, task ScheduledTask) error {
	if task.SiteID == uuid.Nil || task.TaskKey == "" || task.JobType == "" {
		return ErrInvalid
	}
	interval, err := task.interval()
	if err != nil {
		return err
	}
	if task.Queue == "" {
		task.Queue = "default"
	}
	if task.MaxAttempts <= 0 {
		task.MaxAttempts = DefaultBackgroundJobAttempts
	}
	if task.MaxAttempts > 25 {
		task.MaxAttempts = 25
	}
	task.TimeoutSeconds = normalizedJobTimeout(task.TimeoutSeconds)
	now, err := s.outboxNow(ctx, tx)
	if err != nil {
		return err
	}
	nextRun := task.NextRunAt
	if nextRun.IsZero() {
		nextRun = now.Add(interval)
	}
	q := `INSERT INTO scheduled_tasks(site_id,task_key,module_owner,job_type,queue,interval_seconds,max_attempts,timeout_seconds,enabled,next_run_at,updated_at)
			VALUES (?,?,?,?,?,?,?,?,?,?,?)`
	if s.engine == PostgreSQL {
		q += ` ON CONFLICT(site_id,task_key) DO UPDATE SET module_owner=EXCLUDED.module_owner,job_type=EXCLUDED.job_type,
				queue=EXCLUDED.queue,interval_seconds=EXCLUDED.interval_seconds,max_attempts=EXCLUDED.max_attempts,
				timeout_seconds=EXCLUDED.timeout_seconds,updated_at=EXCLUDED.updated_at`
	} else {
		q += ` ON DUPLICATE KEY UPDATE module_owner=VALUES(module_owner),job_type=VALUES(job_type),
				queue=VALUES(queue),interval_seconds=VALUES(interval_seconds),max_attempts=VALUES(max_attempts),
				timeout_seconds=VALUES(timeout_seconds),updated_at=VALUES(updated_at)`
	}
	_, err = tx.ExecContext(ctx, s.bind(q), s.id(task.SiteID), task.TaskKey, task.ModuleOwner, task.JobType,
		task.Queue, task.IntervalSeconds, task.MaxAttempts, task.TimeoutSeconds, task.Enabled, nextRun.UTC(), now)
	return err

}

// SetScheduledTaskEnabled toggles one scheduled task on or off.
func (s *Store) SetScheduledTaskEnabled(ctx context.Context, siteID uuid.UUID, taskKey string, enabled bool) error {
	return s.runWrite(ctx, func(tx *sql.Tx) error {
		now, err := s.outboxNow(ctx, tx)
		if err != nil {
			return err
		}
		res, err := tx.ExecContext(ctx, s.bind(`UPDATE scheduled_tasks SET enabled=?,updated_at=? WHERE site_id=? AND task_key=?`),
			enabled, now, s.id(siteID), taskKey)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return ErrNotFound
		}
		return nil
	})
}

// TriggerScheduledTaskNow enqueues one immediate run of a registered scheduled task.
func (s *Store) TriggerScheduledTaskNow(ctx context.Context, siteID uuid.UUID, taskKey string) (BackgroundJob, error) {
	var job BackgroundJob
	err := s.runWrite(ctx, func(tx *sql.Tx) error {
		var t ScheduledTask
		err := tx.QueryRowContext(ctx, s.bind(`SELECT task_key,module_owner,job_type,queue,interval_seconds,max_attempts,timeout_seconds
			FROM scheduled_tasks WHERE site_id=? AND task_key=? FOR UPDATE`), s.id(siteID), taskKey).Scan(
			&t.TaskKey, &t.ModuleOwner, &t.JobType, &t.Queue, &t.IntervalSeconds, &t.MaxAttempts, &t.TimeoutSeconds)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		now, err := s.outboxNow(ctx, tx)
		if err != nil {
			return err
		}
		var created bool
		job, created, err = s.EnqueueJobTx(ctx, tx, BackgroundJobInput{
			SiteID:         siteID,
			Queue:          t.Queue,
			JobType:        t.JobType,
			ModuleOwner:    t.ModuleOwner,
			UniqueKey:      "schedule:" + t.TaskKey,
			PayloadSummary: "Scheduled task: " + t.TaskKey,
			MaxAttempts:    t.MaxAttempts,
			TimeoutSeconds: t.TimeoutSeconds,
		})
		if err != nil {
			return err
		}
		outcome := "enqueued"
		if !created {
			outcome = "deduped"
		}
		_, err = tx.ExecContext(ctx, s.bind(`UPDATE scheduled_tasks SET last_run_at=?,last_job_id=?,last_outcome=?,updated_at=?
			WHERE site_id=? AND task_key=?`), now, s.id(job.JobID), outcome, now, s.id(siteID), taskKey)
		return err
	})
	return job, err
}

// DispatchDueScheduledTasks claims due enabled tasks atomically and enqueues their jobs.
func (s *Store) DispatchDueScheduledTasks(ctx context.Context, siteID uuid.UUID) (int, error) {
	dispatched := 0
	err := s.runWrite(ctx, func(tx *sql.Tx) error {
		now, err := s.outboxNow(ctx, tx)
		if err != nil {
			return err
		}
		rows, err := tx.QueryContext(ctx, s.bind(`SELECT task_key,module_owner,job_type,queue,interval_seconds,max_attempts,timeout_seconds
			FROM scheduled_tasks WHERE site_id=? AND enabled=TRUE AND next_run_at<=?
			ORDER BY next_run_at ASC LIMIT 8 FOR UPDATE SKIP LOCKED`), s.id(siteID), now)
		if err != nil {
			return err
		}
		var due []ScheduledTask
		for rows.Next() {
			var t ScheduledTask
			if err := rows.Scan(&t.TaskKey, &t.ModuleOwner, &t.JobType, &t.Queue, &t.IntervalSeconds, &t.MaxAttempts, &t.TimeoutSeconds); err != nil {
				rows.Close()
				return err
			}
			due = append(due, t)
		}
		if err := errors.Join(rows.Err(), rows.Close()); err != nil {
			return err
		}
		for _, t := range due {
			interval, err := t.interval()
			if err != nil {
				return err
			}
			job, created, err := s.EnqueueJobTx(ctx, tx, BackgroundJobInput{
				SiteID:         siteID,
				Queue:          t.Queue,
				JobType:        t.JobType,
				ModuleOwner:    t.ModuleOwner,
				UniqueKey:      "schedule:" + t.TaskKey,
				PayloadSummary: "Scheduled task: " + t.TaskKey,
				MaxAttempts:    t.MaxAttempts,
				TimeoutSeconds: t.TimeoutSeconds,
			})
			if err != nil {
				return err
			}
			outcome := "enqueued"
			if !created {
				outcome = "deduped"
			}
			nextRun := now.Add(interval)
			if _, err := tx.ExecContext(ctx, s.bind(`UPDATE scheduled_tasks SET next_run_at=?,last_run_at=?,last_job_id=?,last_outcome=?,updated_at=?
				WHERE site_id=? AND task_key=?`), nextRun, now, s.id(job.JobID), outcome, now, s.id(siteID), t.TaskKey); err != nil {
				return err
			}
			dispatched++
		}
		return nil
	})
	return dispatched, err
}

// ReportWorkerHeartbeat records this worker process's liveness and concurrency slots.
func (s *Store) ReportWorkerHeartbeat(ctx context.Context, siteID uuid.UUID, hb WorkerHeartbeat) error {
	rawQueues, err := json.Marshal(hb.Queues)
	if err != nil {
		return err
	}
	if len(hb.Hostname) > 128 {
		hb.Hostname = hb.Hostname[:128]
	}
	return s.runWrite(ctx, func(tx *sql.Tx) error {
		now, err := s.outboxNow(ctx, tx)
		if err != nil {
			return err
		}
		q := `INSERT INTO worker_heartbeats(site_id,worker_id,hostname,queues_json,active_jobs,max_concurrency,started_at,last_seen_at,build_version)
			VALUES (?,?,?,?,?,?,?,?,?)`
		if s.engine == PostgreSQL {
			q += ` ON CONFLICT(site_id,worker_id) DO UPDATE SET hostname=EXCLUDED.hostname,queues_json=EXCLUDED.queues_json,
				active_jobs=EXCLUDED.active_jobs,max_concurrency=EXCLUDED.max_concurrency,last_seen_at=EXCLUDED.last_seen_at,build_version=EXCLUDED.build_version`
		} else {
			q += ` ON DUPLICATE KEY UPDATE hostname=VALUES(hostname),queues_json=VALUES(queues_json),
				active_jobs=VALUES(active_jobs),max_concurrency=VALUES(max_concurrency),last_seen_at=VALUES(last_seen_at),build_version=VALUES(build_version)`
		}
		_, err = tx.ExecContext(ctx, s.bind(q), s.id(siteID), s.id(hb.WorkerID), hb.Hostname, string(rawQueues),
			hb.ActiveJobs, hb.MaxConcurrency, hb.StartedAt.UTC(), now, hb.BuildVersion)
		if err != nil {
			return err
		}
		_, _ = tx.ExecContext(ctx, s.bind(`DELETE FROM worker_heartbeats WHERE site_id=? AND last_seen_at<?`),
			s.id(siteID), now.Add(-5*time.Minute))
		return nil
	})
}

// QueueOverview aggregates queue depths, pause flags, workers, schedules, and mail/outbox rollups.
func (s *Store) QueueOverview(ctx context.Context, siteID uuid.UUID) (QueueOverview, error) {
	return s.QueueOverviewPage(ctx, siteID, "")
}

// QueueOverviewPage keeps recurring task pages bounded and ordered by their unique key.
func (s *Store) QueueOverviewPage(ctx context.Context, siteID uuid.UUID, after string) (QueueOverview, error) {
	out := QueueOverview{
		Queues:    []QueueSummary{},
		Workers:   []WorkerHeartbeat{},
		Schedules: []ScheduledTask{},
	}
	if err := s.db.QueryRowContext(ctx, "SELECT "+s.databaseClock()).Scan(&out.CheckedAt); err != nil {
		return out, err
	}
	now := out.CheckedAt.UTC()
	cutoff24h := now.Add(-24 * time.Hour)

	byQueue := map[string]*QueueSummary{}
	ensure := func(name string) *QueueSummary {
		if q, ok := byQueue[name]; ok {
			return q
		}
		q := &QueueSummary{Queue: name}
		byQueue[name] = q
		return q
	}
	for _, def := range []string{"critical", "default", "webhooks", "bulk"} {
		ensure(def)
	}

	ctrlRows, err := s.db.QueryContext(ctx, s.bind(`SELECT queue,paused FROM queue_controls WHERE site_id=?`), s.id(siteID))
	if err != nil {
		return out, err
	}
	for ctrlRows.Next() {
		var name string
		var paused bool
		if err := ctrlRows.Scan(&name, &paused); err == nil {
			ensure(name).Paused = paused
		}
	}
	ctrlRows.Close()

	jobRows, err := s.db.QueryContext(ctx, s.bind(`SELECT queue,state,COUNT(*),MIN(available_at),SUM(CASE WHEN available_at>? THEN 1 ELSE 0 END)
		FROM background_jobs WHERE site_id=? AND (state IN ('ready','leased','failed','exhausted','held_restore') OR (state='completed' AND finished_at>=?))
		GROUP BY queue,state`), now, s.id(siteID), cutoff24h)
	if err != nil {
		return out, err
	}
	for jobRows.Next() {
		var queue, state string
		var count, delayed int64
		var minAvail sql.NullTime
		if err := jobRows.Scan(&queue, &state, &count, &minAvail, &delayed); err != nil {
			jobRows.Close()
			return out, err
		}
		qs := ensure(queue)
		switch state {
		case "ready":
			qs.Ready, qs.Delayed = count-delayed, delayed
			if minAvail.Valid && minAvail.Time.Before(now) {
				qs.OldestReadyAgeSec = int64(now.Sub(minAvail.Time).Seconds())
			}
		case "leased":
			qs.Leased = count
		case "failed":
			qs.Failed = count
		case "exhausted":
			qs.Exhausted = count
		case "held_restore":
			qs.HeldRestore = count
		case "completed":
			qs.Completed24h = count
		}
	}
	if err := errors.Join(jobRows.Err(), jobRows.Close()); err != nil {
		return out, err
	}

	for _, q := range byQueue {
		out.Queues = append(out.Queues, *q)
	}

	hbRows, err := s.db.QueryContext(ctx, s.bind(`SELECT worker_id,hostname,queues_json,active_jobs,max_concurrency,started_at,last_seen_at,build_version
		FROM worker_heartbeats WHERE site_id=? AND last_seen_at>=? ORDER BY last_seen_at DESC LIMIT 32`),
		s.id(siteID), now.Add(-3*time.Minute))
	if err != nil {
		return out, err
	}
	for hbRows.Next() {
		var hb WorkerHeartbeat
		var qJSON string
		if err := hbRows.Scan(&hb.WorkerID, &hb.Hostname, &qJSON, &hb.ActiveJobs, &hb.MaxConcurrency, &hb.StartedAt, &hb.LastSeenAt, &hb.BuildVersion); err != nil {
			hbRows.Close()
			return out, err
		}
		_ = json.Unmarshal([]byte(qJSON), &hb.Queues)
		out.Workers = append(out.Workers, hb)
	}
	if err := errors.Join(hbRows.Err(), hbRows.Close()); err != nil {
		return out, err
	}

	if err := s.db.QueryRowContext(ctx, s.bind("SELECT COUNT(*) FROM scheduled_tasks WHERE site_id=?"), s.id(siteID)).Scan(&out.ScheduleCount); err != nil {
		return out, err
	}
	schedRows, err := s.db.QueryContext(ctx, s.bind(`SELECT site_id,task_key,module_owner,job_type,queue,interval_seconds,max_attempts,timeout_seconds,enabled,next_run_at,last_run_at,last_job_id,last_outcome
		FROM scheduled_tasks WHERE site_id=? AND task_key>? ORDER BY task_key ASC LIMIT 101`), s.id(siteID), after)
	if err != nil {
		return out, err
	}
	for schedRows.Next() {
		if len(out.Schedules) == 100 {
			out.ScheduleNext = out.Schedules[99].TaskKey
			break
		}
		var t ScheduledTask
		var lastRun sql.NullTime
		var lastJob uuid.NullUUID
		if err := schedRows.Scan(&t.SiteID, &t.TaskKey, &t.ModuleOwner, &t.JobType, &t.Queue, &t.IntervalSeconds,
			&t.MaxAttempts, &t.TimeoutSeconds, &t.Enabled, &t.NextRunAt, &lastRun, &lastJob, &t.LastOutcome); err != nil {
			schedRows.Close()
			return out, err
		}
		if lastRun.Valid {
			lt := lastRun.Time.UTC()
			t.LastRunAt = &lt
		}
		if lastJob.Valid {
			t.LastJobID = lastJob.UUID
		}
		out.Schedules = append(out.Schedules, t)
	}
	if err := errors.Join(schedRows.Err(), schedRows.Close()); err != nil {
		return out, err
	}

	if err := s.db.QueryRowContext(ctx, s.bind(`SELECT COUNT(*) FROM mail_intents WHERE site_id=? AND state IN ('queued','leased')`), s.id(siteID)).Scan(&out.PendingMail); err != nil {
		return out, err
	}
	if err := s.db.QueryRowContext(ctx, s.bind(`SELECT COUNT(*) FROM mail_intents WHERE site_id=? AND state='failed'`), s.id(siteID)).Scan(&out.FailedMail); err != nil {
		return out, err
	}
	if err := s.db.QueryRowContext(ctx, s.bind(`SELECT COUNT(*) FROM mail_intents WHERE site_id=? AND state='unknown'`), s.id(siteID)).Scan(&out.UnknownMail); err != nil {
		return out, err
	}
	if err := s.db.QueryRowContext(ctx, s.bind(`SELECT COUNT(*) FROM outbox_deliveries WHERE site_id=? AND state IN ('ready','leased')`), s.id(siteID)).Scan(&out.OutboxReady); err != nil {
		return out, err
	}
	if err := s.db.QueryRowContext(ctx, s.bind(`SELECT COUNT(*) FROM outbox_deliveries WHERE site_id=? AND state='failed'`), s.id(siteID)).Scan(&out.OutboxFail); err != nil {
		return out, err
	}
	if err := s.db.QueryRowContext(ctx, s.bind(`SELECT COUNT(*) FROM outbox e WHERE e.site_id=? AND NOT EXISTS (
		SELECT 1 FROM outbox_deliveries d WHERE d.site_id=e.site_id AND d.event_id=e.event_id)`), s.id(siteID)).Scan(&out.OutboxPendingDiscovery); err != nil {
		return out, err
	}

	return out, nil
}
