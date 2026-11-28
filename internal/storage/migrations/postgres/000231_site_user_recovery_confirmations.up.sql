CREATE TABLE site_user_recovery_confirmations (
site_id UUID NOT NULL,
user_id UUID NOT NULL,
email VARCHAR(254) NOT NULL CHECK (OCTET_LENGTH(email) BETWEEN 1 AND 254),
token_digest BYTEA NOT NULL CHECK (OCTET_LENGTH(token_digest) = 32),
credential_version BIGINT NOT NULL CHECK (credential_version > 0),
expires_at TIMESTAMPTZ NOT NULL,
mail_id UUID NOT NULL,
PRIMARY KEY (site_id, user_id),
UNIQUE (site_id, token_digest),
UNIQUE (site_id, mail_id),
FOREIGN KEY (site_id, user_id) REFERENCES site_users(site_id, user_id) ON DELETE CASCADE
);
