CREATE TABLE discussion_submission_limits (
site_id UUID PRIMARY KEY,
window_start BIGINT NOT NULL,
bucket_key BYTEA NOT NULL CHECK (octet_length(bucket_key) = 32),
bucket_counts BYTEA NOT NULL CHECK (octet_length(bucket_counts) = 4096),
total INTEGER NOT NULL CHECK (total >= 0 AND total <= 100000),
client_limit SMALLINT NOT NULL DEFAULT 5 CHECK (client_limit BETWEEN 1 AND 255),
site_limit INTEGER NOT NULL DEFAULT 120,
policy_version BIGINT NOT NULL DEFAULT 0 CHECK (policy_version >= 0),
CHECK (site_limit >= client_limit AND site_limit <= 100000)
);
