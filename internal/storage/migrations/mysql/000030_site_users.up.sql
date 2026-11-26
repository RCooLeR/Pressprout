CREATE TABLE site_users (
site_id BINARY(16) NOT NULL,
user_id BINARY(16) NOT NULL,
username VARBINARY(64) NOT NULL,
password_verifier VARCHAR(128) NOT NULL,
credential_version BIGINT NOT NULL DEFAULT 1 CHECK (credential_version > 0),
role VARCHAR(16) NOT NULL CHECK (role IN ('admin','editor','translator','publisher')),
locale VARBINARY(64) NOT NULL,
object_id BINARY(16),
PRIMARY KEY (site_id, user_id),
UNIQUE (site_id, username)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;
