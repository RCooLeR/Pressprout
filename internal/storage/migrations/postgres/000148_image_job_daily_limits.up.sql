CREATE TABLE image_job_daily_limits (
site_id UUID PRIMARY KEY,
day_utc CHAR(10) NOT NULL,
jobs_created BIGINT NOT NULL CHECK (jobs_created BETWEEN 0 AND 1000)
);
