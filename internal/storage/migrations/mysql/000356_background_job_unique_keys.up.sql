CREATE TABLE IF NOT EXISTS background_job_unique_keys (
    site_id BINARY(16) NOT NULL,
    queue VARCHAR(64) NOT NULL,
    job_type VARCHAR(128) NOT NULL,
    unique_key VARCHAR(128) NOT NULL,
    job_id BINARY(16) NOT NULL,
    PRIMARY KEY (site_id, queue, job_type, unique_key),
    FOREIGN KEY (site_id, job_id) REFERENCES background_jobs(site_id, job_id) ON DELETE CASCADE
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;
