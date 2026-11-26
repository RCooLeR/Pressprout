CREATE TABLE user_sessions (
site_id BINARY(16) NOT NULL,
user_id BINARY(16) NOT NULL,
token_digest BINARY(32) NOT NULL,
credential_version BIGINT NOT NULL CHECK (credential_version > 0),
expires_at DATETIME(6) NOT NULL,
PRIMARY KEY (site_id, token_digest),
KEY user_sessions_user (site_id, user_id),
FOREIGN KEY (site_id, user_id) REFERENCES site_users(site_id, user_id) ON DELETE CASCADE
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;
