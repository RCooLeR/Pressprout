CREATE TABLE IF NOT EXISTS scheduled_tasks (
    site_id BINARY(16) NOT NULL,
    task_key VARCHAR(128) NOT NULL,
    module_owner VARCHAR(64) NOT NULL DEFAULT '',
    job_type VARCHAR(128) NOT NULL,
    queue VARCHAR(64) NOT NULL DEFAULT 'default',
    interval_seconds INT NOT NULL,
    enabled BOOLEAN NOT NULL DEFAULT TRUE,
    next_run_at DATETIME(6) NOT NULL,
    last_run_at DATETIME(6),
    last_job_id BINARY(16),
    last_outcome VARCHAR(32) NOT NULL DEFAULT '',
    updated_at DATETIME(6) NOT NULL,
    PRIMARY KEY (site_id, task_key)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;
