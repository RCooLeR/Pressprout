CREATE TABLE IF NOT EXISTS background_job_attempts (
    site_id UUID NOT NULL,
    job_id UUID NOT NULL,
    attempt INT NOT NULL,
    worker_id UUID NOT NULL,
    started_at TIMESTAMPTZ NOT NULL,
    finished_at TIMESTAMPTZ NOT NULL,
    duration_ms BIGINT NOT NULL DEFAULT 0,
    outcome VARCHAR(24) NOT NULL,
    error_code VARCHAR(64) NOT NULL DEFAULT '',
    error_detail VARCHAR(512) NOT NULL DEFAULT '',
    PRIMARY KEY (site_id, job_id, attempt),
    FOREIGN KEY (site_id, job_id) REFERENCES background_jobs(site_id, job_id) ON DELETE CASCADE
);
