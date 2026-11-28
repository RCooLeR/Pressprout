CREATE TABLE site_user_recovery_confirmations (
site_id BINARY(16) NOT NULL,
user_id BINARY(16) NOT NULL,
email VARCHAR(254) NOT NULL CHECK (OCTET_LENGTH(email) BETWEEN 1 AND 254),
token_digest BINARY(32) NOT NULL,
credential_version BIGINT NOT NULL CHECK (credential_version > 0),
expires_at DATETIME(6) NOT NULL,
mail_id BINARY(16) NOT NULL,
PRIMARY KEY (site_id, user_id),
UNIQUE KEY site_user_recovery_confirmation_token (site_id, token_digest),
UNIQUE KEY site_user_recovery_confirmation_mail (site_id, mail_id),
FOREIGN KEY (site_id, user_id) REFERENCES site_users(site_id, user_id) ON DELETE CASCADE
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;
