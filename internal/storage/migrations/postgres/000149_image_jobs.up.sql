CREATE TABLE image_jobs (
site_id UUID NOT NULL,
job_id UUID NOT NULL,
actor_id UUID NOT NULL,
fingerprint CHAR(64) COLLATE "C" NOT NULL,
provider_fingerprint CHAR(64) COLLATE "C" NOT NULL,
model VARCHAR(200) NOT NULL,
prompt TEXT NOT NULL,
provider_id VARCHAR(128) NOT NULL,
state VARCHAR(20) NOT NULL CHECK (state IN ('queued','leased','submitting','running','cancel_requested','completed','failed','cancelled','uncertain')),
outcome_code VARCHAR(64) NOT NULL,
created_at TIMESTAMPTZ NOT NULL,
updated_at TIMESTAMPTZ NOT NULL,
available_at TIMESTAMPTZ NOT NULL,
lease_owner UUID,
lease_token UUID,
version_id UUID,
PRIMARY KEY (site_id,job_id),
FOREIGN KEY (site_id,actor_id) REFERENCES site_users(site_id,user_id),
FOREIGN KEY (site_id,version_id) REFERENCES private_file_versions(site_id,version_id),
CHECK ((state='completed')=(version_id IS NOT NULL)),
CHECK ((lease_owner IS NULL)=(lease_token IS NULL))
);
CREATE INDEX image_jobs_ready ON image_jobs(site_id,provider_fingerprint,state,available_at,job_id);
CREATE INDEX image_jobs_newest ON image_jobs(site_id,created_at,job_id);
