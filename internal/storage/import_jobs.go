package storage

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
)

// Import job states. A queued job waits for the server's import worker; running and stopping
// jobs hold a lease the worker renews; stopped and failed jobs keep their files and can resume;
// completed and discarded jobs have released them.
const (
	ImportQueued    = "queued"
	ImportRunning   = "running"
	ImportStopping  = "stopping"
	ImportStopped   = "stopped"
	ImportCompleted = "completed"
	ImportFailed    = "failed"
	ImportDiscarded = "discarded"
)

// MaxImportReportBytes bounds the JSON report a finished job keeps.
const MaxImportReportBytes = 4 << 20

// ImportJob is a desk WordPress import that runs on the server, apart from the request that
// uploaded it, and records its progress so the desk can follow it from any tab.
type ImportJob struct {
	JobID         uuid.UUID  `json:"job_id"`
	State         string     `json:"state"`
	Phase         string     `json:"phase"`
	ActorID       uuid.UUID  `json:"actor_id"`
	Actor         string     `json:"actor,omitempty"`
	Publish       bool       `json:"publish"`
	PathTemplates bool       `json:"path_templates"`
	HasUploads    bool       `json:"has_uploads"`
	SourceName    string     `json:"source_name"`
	ItemsTotal    int64      `json:"items_total"`
	ItemsDone     int64      `json:"items_done"`
	Attempts      int        `json:"attempts"`
	Problem       string     `json:"problem,omitempty"`
	CreatedAt     time.Time  `json:"created_at"`
	StartedAt     *time.Time `json:"started_at,omitempty"`
	UpdatedAt     time.Time  `json:"updated_at"`
	FinishedAt    *time.Time `json:"finished_at,omitempty"`
	// Report is the importer's JSON report once the job finished, when asked for.
	Report []byte    `json:"-"`
	HostID uuid.UUID `json:"-"`
}

// Active reports whether the worker owns or will own the job.
func (j ImportJob) Active() bool {
	return j.State == ImportQueued || j.State == ImportRunning || j.State == ImportStopping
}

const importJobColumns = `j.job_id,j.state,j.phase,j.actor_id,COALESCE(u.username,''),j.publish,j.path_templates,j.has_uploads,j.source_name,
	j.items_total,j.items_done,j.attempts,j.problem,j.created_at,j.started_at,j.updated_at,j.finished_at,j.host_id`

const importJobFrom = ` FROM import_jobs j LEFT JOIN site_users u ON u.site_id=j.site_id AND u.user_id=j.actor_id`

func scanImportJob(scan func(...any) error) (ImportJob, error) {
	var job ImportJob
	var started, finished sql.NullTime
	err := scan(&job.JobID, &job.State, &job.Phase, &job.ActorID, &job.Actor, &job.Publish, &job.PathTemplates, &job.HasUploads, &job.SourceName,
		&job.ItemsTotal, &job.ItemsDone, &job.Attempts, &job.Problem, &job.CreatedAt, &started, &job.UpdatedAt, &finished, &job.HostID)
	if started.Valid {
		job.StartedAt = &started.Time
	}
	if finished.Valid {
		job.FinishedAt = &finished.Time
	}
	return job, err
}

// CreateImportJob queues a job whose files the caller already stored under its ID.
func (s *Store) CreateImportJob(ctx context.Context, site uuid.UUID, job ImportJob) (ImportJob, error) {
	if site == uuid.Nil || job.JobID == uuid.Nil || job.ActorID == uuid.Nil || job.HostID == uuid.Nil || job.ItemsTotal < 0 ||
		!validImportText(job.SourceName, 255) || job.SourceName == "" {
		return ImportJob{}, ErrInvalid
	}
	now := s.now().UTC().Truncate(time.Microsecond)
	var created ImportJob
	err := s.runWrite(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, s.bind(`INSERT INTO import_jobs(site_id,job_id,kind,state,phase,actor_id,host_id,publish,path_templates,has_uploads,
			source_name,items_total,items_done,attempts,problem,created_at,updated_at) VALUES (?,?,'wordpress','queued','waiting',?,?,?,?,?,?,?,0,0,'',?,?)`),
			s.id(site), s.id(job.JobID), s.id(job.ActorID), s.id(job.HostID), job.Publish, job.PathTemplates, job.HasUploads,
			job.SourceName, job.ItemsTotal, now, now)
		if uniqueViolation(err) {
			return ErrConflict
		}
		if err != nil {
			return err
		}
		created, err = scanImportJob(tx.QueryRowContext(ctx, s.bind(`SELECT `+importJobColumns+importJobFrom+` WHERE j.site_id=? AND j.job_id=?`),
			s.id(site), s.id(job.JobID)).Scan)
		return err
	})
	if err != nil {
		return ImportJob{}, err
	}
	return created, nil
}

func validImportText(value string, limit int) bool {
	return utf8.ValidString(value) && utf8.RuneCountInString(value) <= limit && !strings.ContainsFunc(value, func(r rune) bool { return r < 0x20 || r == 0x7f })
}

// ImportJob reads one job without its report.
func (s *Store) ImportJob(ctx context.Context, site, job uuid.UUID) (ImportJob, error) {
	if site == uuid.Nil || job == uuid.Nil {
		return ImportJob{}, ErrInvalid
	}
	result, err := scanImportJob(s.db.QueryRowContext(ctx, s.bind(`SELECT `+importJobColumns+importJobFrom+` WHERE j.site_id=? AND j.job_id=?`),
		s.id(site), s.id(job)).Scan)
	if errors.Is(err, sql.ErrNoRows) {
		return ImportJob{}, ErrNotFound
	}
	return result, err
}

// ImportJobReport reads the report a finished job kept, or nil.
func (s *Store) ImportJobReport(ctx context.Context, site, job uuid.UUID) ([]byte, error) {
	var report sql.NullString
	err := s.db.QueryRowContext(ctx, s.bind(`SELECT report FROM import_jobs WHERE site_id=? AND job_id=?`), s.id(site), s.id(job)).Scan(&report)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil || !report.Valid {
		return nil, err
	}
	return []byte(report.String), nil
}

// ImportJobs lists the site's jobs, newest first.
func (s *Store) ImportJobs(ctx context.Context, site uuid.UUID, limit int) ([]ImportJob, error) {
	return s.ImportJobsAfter(ctx, site, uuid.Nil, limit)
}

// ImportJobsAfter continues in descending creation time and job ID order.
func (s *Store) ImportJobsAfter(ctx context.Context, site, after uuid.UUID, limit int) ([]ImportJob, error) {
	if site == uuid.Nil || limit < 1 || limit > 100 {
		return nil, ErrInvalid
	}
	query := `SELECT ` + importJobColumns + importJobFrom + ` WHERE j.site_id=?`
	args := []any{s.id(site)}
	if after != uuid.Nil {
		cursor, err := s.ImportJob(ctx, site, after)
		if err != nil {
			return nil, err
		}
		query += ` AND (j.created_at<? OR (j.created_at=? AND j.job_id<?))`
		args = append(args, cursor.CreatedAt, cursor.CreatedAt, s.id(after))
	}
	rows, err := s.db.QueryContext(ctx, s.bind(query+` ORDER BY j.created_at DESC,j.job_id DESC LIMIT ?`), append(args, limit)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	jobs := []ImportJob{}
	for rows.Next() {
		job, err := scanImportJob(rows.Scan)
		if err != nil {
			return nil, err
		}
		jobs = append(jobs, job)
	}
	return jobs, rows.Err()
}

// ClaimImportJob gives the worker the oldest queued job, or a running or stopping job whose
// lease expired (its server stopped), while no other job of the site holds a live lease.
// A stopping job whose worker vanished becomes stopped instead. ErrNotFound means nothing to do.
func (s *Store) ClaimImportJob(ctx context.Context, site, worker uuid.UUID, lease time.Duration) (ImportJob, error) {
	if site == uuid.Nil || worker == uuid.Nil || lease <= 0 {
		return ImportJob{}, ErrInvalid
	}
	var claimed uuid.UUID
	err := s.runWrite(ctx, func(tx *sql.Tx) error {
		now := s.now().UTC().Truncate(time.Microsecond)
		rows, err := tx.QueryContext(ctx, s.bind(`SELECT job_id,state,lease_expires_at FROM import_jobs
			WHERE site_id=? AND state IN ('queued','running','stopping') ORDER BY created_at,job_id FOR UPDATE`), s.id(site))
		if err != nil {
			return err
		}
		type candidate struct {
			id    uuid.UUID
			state string
			until sql.NullTime
		}
		var candidates []candidate
		for rows.Next() {
			var c candidate
			if err := rows.Scan(&c.id, &c.state, &c.until); err != nil {
				rows.Close()
				return err
			}
			candidates = append(candidates, c)
		}
		if err := errors.Join(rows.Err(), rows.Close()); err != nil {
			return err
		}
		for _, c := range candidates {
			if c.state != ImportQueued && c.until.Valid && c.until.Time.After(now) {
				return ErrNotFound // another worker holds a live lease
			}
		}
		for _, c := range candidates {
			if c.state == ImportStopping {
				if _, err := tx.ExecContext(ctx, s.bind(`UPDATE import_jobs SET state='stopped',lease_owner=NULL,lease_expires_at=NULL,updated_at=?,finished_at=?
					WHERE site_id=? AND job_id=?`), now, now, s.id(site), s.id(c.id)); err != nil {
					return err
				}
				continue
			}
			_, err := tx.ExecContext(ctx, s.bind(`UPDATE import_jobs SET state='running',lease_owner=?,lease_expires_at=?,attempts=attempts+1,
				started_at=COALESCE(started_at,?),updated_at=?,problem='' WHERE site_id=? AND job_id=?`),
				s.id(worker), now.Add(lease), now, now, s.id(site), s.id(c.id))
			if err != nil {
				return err
			}
			claimed = c.id
			return nil
		}
		return ErrNotFound
	})
	if err != nil {
		return ImportJob{}, err
	}
	return s.ImportJob(ctx, site, claimed)
}

// RenewImportJob records progress and extends the worker's lease. stop is true once an
// operator asked the job to stop. ErrConflict means the worker no longer owns the job.
func (s *Store) RenewImportJob(ctx context.Context, site, job, worker uuid.UUID, lease time.Duration, phase string, done, total int64) (stop bool, err error) {
	if site == uuid.Nil || job == uuid.Nil || worker == uuid.Nil || lease <= 0 || (phase != "unpacking" && phase != "importing") || done < 0 || total < 0 {
		return false, ErrInvalid
	}
	now := s.now().UTC().Truncate(time.Microsecond)
	result, err := s.db.ExecContext(ctx, s.bind(`UPDATE import_jobs SET lease_expires_at=?,phase=?,items_done=?,items_total=?,updated_at=?
		WHERE site_id=? AND job_id=? AND lease_owner=? AND state IN ('running','stopping')`),
		now.Add(lease), phase, done, total, now, s.id(site), s.id(job), s.id(worker))
	if err != nil {
		return false, err
	}
	if changed, err := result.RowsAffected(); err != nil || changed == 0 {
		return false, errors.Join(err, ErrConflict)
	}
	var state string
	err = s.db.QueryRowContext(ctx, s.bind(`SELECT state FROM import_jobs WHERE site_id=? AND job_id=?`), s.id(site), s.id(job)).Scan(&state)
	return state == ImportStopping, err
}

// FinishImportJob ends the worker's run: completed with its report, failed with a problem,
// or stopped. ErrConflict means the worker no longer owns the job.
func (s *Store) FinishImportJob(ctx context.Context, site, job, worker uuid.UUID, state string, report []byte, problem string) error {
	if site == uuid.Nil || job == uuid.Nil || worker == uuid.Nil || (state != ImportCompleted && state != ImportFailed && state != ImportStopped) ||
		len(report) > MaxImportReportBytes {
		return ErrInvalid
	}
	if !validImportText(problem, 1024) {
		problem = strings.ToValidUTF8(problem, "")
		if runes := []rune(problem); len(runes) > 1024 {
			problem = string(runes[:1024])
		}
		problem = strings.Map(func(r rune) rune {
			if r < 0x20 || r == 0x7f {
				return ' '
			}
			return r
		}, problem)
	}
	var stored any
	if report != nil {
		stored = string(report)
	}
	now := s.now().UTC().Truncate(time.Microsecond)
	result, err := s.db.ExecContext(ctx, s.bind(`UPDATE import_jobs SET state=?,report=COALESCE(?,report),problem=?,lease_owner=NULL,lease_expires_at=NULL,
		updated_at=?,finished_at=? WHERE site_id=? AND job_id=? AND lease_owner=? AND state IN ('running','stopping')`),
		state, stored, problem, now, now, s.id(site), s.id(job), s.id(worker))
	if err != nil {
		return err
	}
	if changed, err := result.RowsAffected(); err != nil || changed == 0 {
		return errors.Join(err, ErrConflict)
	}
	return nil
}

// StopImportJob stops a queued job at once and asks a running one to stop at its next
// checkpoint. Other states return ErrConflict.
func (s *Store) StopImportJob(ctx context.Context, site, job uuid.UUID) (ImportJob, error) {
	now := s.now().UTC().Truncate(time.Microsecond)
	return s.moveImportJob(ctx, site, job, func(tx *sql.Tx, state string) error {
		switch state {
		case ImportQueued:
			_, err := tx.ExecContext(ctx, s.bind(`UPDATE import_jobs SET state='stopped',updated_at=?,finished_at=? WHERE site_id=? AND job_id=?`),
				now, now, s.id(site), s.id(job))
			return err
		case ImportRunning:
			_, err := tx.ExecContext(ctx, s.bind(`UPDATE import_jobs SET state='stopping',updated_at=? WHERE site_id=? AND job_id=?`), now, s.id(site), s.id(job))
			return err
		}
		return ErrConflict
	})
}

// ResumeImportJob queues a stopped or failed job again; the importer continues from its
// checkpoints, so finished items are not written twice.
func (s *Store) ResumeImportJob(ctx context.Context, site, job uuid.UUID) (ImportJob, error) {
	now := s.now().UTC().Truncate(time.Microsecond)
	return s.moveImportJob(ctx, site, job, func(tx *sql.Tx, state string) error {
		if state != ImportStopped && state != ImportFailed {
			return ErrConflict
		}
		_, err := tx.ExecContext(ctx, s.bind(`UPDATE import_jobs SET state='queued',phase='waiting',problem='',updated_at=?,finished_at=NULL WHERE site_id=? AND job_id=?`),
			now, s.id(site), s.id(job))
		return err
	})
}

// DiscardImportJob marks a stopped or failed job discarded before file removal.
func (s *Store) DiscardImportJob(ctx context.Context, site, job uuid.UUID) (ImportJob, error) {
	now := s.now().UTC().Truncate(time.Microsecond)
	return s.moveImportJob(ctx, site, job, func(tx *sql.Tx, state string) error {
		if state == ImportDiscarded {
			return nil // Retry cleanup after a failed removal.
		}
		if state != ImportStopped && state != ImportFailed {
			return ErrConflict
		}
		_, err := tx.ExecContext(ctx, s.bind(`UPDATE import_jobs SET state='discarded',updated_at=? WHERE site_id=? AND job_id=?`), now, s.id(site), s.id(job))
		return err
	})
}

func (s *Store) moveImportJob(ctx context.Context, site, job uuid.UUID, move func(*sql.Tx, string) error) (ImportJob, error) {
	if site == uuid.Nil || job == uuid.Nil {
		return ImportJob{}, ErrInvalid
	}
	err := s.runWrite(ctx, func(tx *sql.Tx) error {
		var state string
		err := tx.QueryRowContext(ctx, s.bind(`SELECT state FROM import_jobs WHERE site_id=? AND job_id=? FOR UPDATE`), s.id(site), s.id(job)).Scan(&state)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		return move(tx, state)
	})
	if err != nil {
		return ImportJob{}, err
	}
	return s.ImportJob(ctx, site, job)
}
