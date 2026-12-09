CREATE TABLE IF NOT EXISTS background_jobs (
    site_id BINARY(16) NOT NULL,
    job_id BINARY(16) NOT NULL,
    queue VARCHAR(64) NOT NULL,
    job_type VARCHAR(128) NOT NULL,
    module_owner VARCHAR(64) NOT NULL DEFAULT '',
    state VARCHAR(24) NOT NULL,
    priority SMALLINT NOT NULL DEFAULT 0,
    unique_key VARCHAR(128) NOT NULL DEFAULT '',
    payload_json MEDIUMTEXT NOT NULL,
    payload_summary VARCHAR(512) NOT NULL DEFAULT '',
    attempts INT NOT NULL DEFAULT 0,
    max_attempts INT NOT NULL DEFAULT 5,
    timeout_seconds INT NOT NULL DEFAULT 60,
    available_at DATETIME(6) NOT NULL,
    lease_owner BINARY(16),
    lease_token BINARY(16),
    lease_expires_at DATETIME(6),
    trace_id BINARY(16),
    last_error_code VARCHAR(64) NOT NULL DEFAULT '',
    last_error_detail VARCHAR(512) NOT NULL DEFAULT '',
    created_at DATETIME(6) NOT NULL,
    started_at DATETIME(6),
    finished_at DATETIME(6),
    PRIMARY KEY (site_id, job_id),
    INDEX background_jobs_claim_idx (site_id, queue, state, available_at, priority, created_at),
    INDEX background_jobs_list_idx (site_id, state, created_at),
    INDEX background_jobs_unique_idx (site_id, queue, job_type, unique_key, state)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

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

CREATE TABLE IF NOT EXISTS queue_controls (
    site_id BINARY(16) NOT NULL,
    queue VARCHAR(64) NOT NULL,
    paused BOOLEAN NOT NULL DEFAULT FALSE,
    updated_at DATETIME(6) NOT NULL,
    PRIMARY KEY (site_id, queue)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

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

CREATE TABLE IF NOT EXISTS worker_heartbeats (
    site_id BINARY(16) NOT NULL,
    worker_id BINARY(16) NOT NULL,
    hostname VARCHAR(128) NOT NULL DEFAULT '',
    queues_json TEXT NOT NULL,
    active_jobs INT NOT NULL DEFAULT 0,
    max_concurrency INT NOT NULL DEFAULT 1,
    started_at DATETIME(6) NOT NULL,
    last_seen_at DATETIME(6) NOT NULL,
    build_version VARCHAR(64) NOT NULL DEFAULT '',
    PRIMARY KEY (site_id, worker_id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;
