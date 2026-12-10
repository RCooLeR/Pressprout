CREATE TABLE IF NOT EXISTS background_job_unique_keys (
    site_id UUID NOT NULL,
    queue VARCHAR(64) NOT NULL,
    job_type VARCHAR(128) NOT NULL,
    unique_key VARCHAR(128) NOT NULL,
    job_id UUID NOT NULL,
    PRIMARY KEY (site_id, queue, job_type, unique_key),
    FOREIGN KEY (site_id, job_id) REFERENCES background_jobs(site_id, job_id) ON DELETE CASCADE
);
INSERT INTO background_job_unique_keys (site_id, queue, job_type, unique_key, job_id)
SELECT site_id, queue, job_type, unique_key, job_id
FROM background_jobs
WHERE unique_key <> '' AND state IN ('ready', 'leased')
ON CONFLICT (site_id, queue, job_type, unique_key) DO NOTHING;
