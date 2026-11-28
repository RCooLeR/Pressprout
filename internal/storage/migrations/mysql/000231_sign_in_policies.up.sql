CREATE TABLE sign_in_policies (
site_id BINARY(16) NOT NULL PRIMARY KEY,
version BIGINT NOT NULL CHECK (version>0),
window_minutes INTEGER NOT NULL CHECK (window_minutes BETWEEN 1 AND 1440),
account_attempts INTEGER NOT NULL CHECK (account_attempts BETWEEN 3 AND 100),
source_attempts INTEGER NOT NULL CHECK (source_attempts BETWEEN 5 AND 1000),
reset_account_attempts INTEGER NOT NULL CHECK (reset_account_attempts BETWEEN 1 AND 100),
reset_source_attempts INTEGER NOT NULL CHECK (reset_source_attempts BETWEEN 5 AND 1000),
reset_confirm_attempts INTEGER NOT NULL CHECK (reset_confirm_attempts BETWEEN 5 AND 1000),
updated_at DATETIME(6) NOT NULL,
updated_by BINARY(16)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;
