CREATE TABLE image_job_daily_limits (
site_id BINARY(16) PRIMARY KEY,
day_utc CHAR(10) NOT NULL,
jobs_created BIGINT NOT NULL CHECK (jobs_created BETWEEN 0 AND 1000)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;
