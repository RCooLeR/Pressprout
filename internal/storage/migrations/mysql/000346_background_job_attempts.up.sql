CREATE TABLE IF NOT EXISTS background_job_attempts (
    site_id BINARY(16) NOT NULL,
    job_id BINARY(16) NOT NULL,
    attempt INT NOT NULL,
    worker_id BINARY(16) NOT NULL,
    started_at DATETIME(6) NOT NULL,
    finished_at DATETIME(6) NOT NULL,
    duration_ms BIGINT NOT NULL DEFAULT 0,
    outcome VARCHAR(24) NOT NULL,
    error_code VARCHAR(64) NOT NULL DEFAULT '',
    error_detail VARCHAR(512) NOT NULL DEFAULT '',
    PRIMARY KEY (site_id, job_id, attempt),
    CONSTRAINT fk_background_job_attempts FOREIGN KEY (site_id, job_id) REFERENCES background_jobs(site_id, job_id) ON DELETE CASCADE
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;
