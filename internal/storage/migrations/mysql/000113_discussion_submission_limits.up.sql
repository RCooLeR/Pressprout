CREATE TABLE discussion_submission_limits (
site_id BINARY(16) PRIMARY KEY,
window_start BIGINT NOT NULL,
bucket_key BINARY(32) NOT NULL,
bucket_counts VARBINARY(4096) NOT NULL CHECK (OCTET_LENGTH(bucket_counts) = 4096),
total INT NOT NULL CHECK (total >= 0 AND total <= 100000),
client_limit SMALLINT NOT NULL DEFAULT 5 CHECK (client_limit BETWEEN 1 AND 255),
site_limit INT NOT NULL DEFAULT 120,
policy_version BIGINT NOT NULL DEFAULT 0 CHECK (policy_version >= 0),
CHECK (site_limit >= client_limit AND site_limit <= 100000)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;
