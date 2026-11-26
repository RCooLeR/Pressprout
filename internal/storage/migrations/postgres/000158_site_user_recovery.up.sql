CREATE TABLE site_user_recovery (
site_id UUID NOT NULL,
user_id UUID NOT NULL,
email VARCHAR(254) NOT NULL CHECK (OCTET_LENGTH(email) BETWEEN 1 AND 254),
token_digest BYTEA NULL CHECK (OCTET_LENGTH(token_digest) = 32),
expires_at TIMESTAMPTZ NULL,
credential_version BIGINT NULL CHECK (credential_version > 0),
mail_id UUID NULL,
PRIMARY KEY (site_id, user_id),
UNIQUE (site_id, token_digest),
UNIQUE (site_id, mail_id),
FOREIGN KEY (site_id, user_id) REFERENCES site_users(site_id, user_id) ON DELETE CASCADE,
CHECK ((token_digest IS NULL AND expires_at IS NULL AND credential_version IS NULL AND mail_id IS NULL)
OR (token_digest IS NOT NULL AND expires_at IS NOT NULL AND credential_version IS NOT NULL AND mail_id IS NOT NULL))
);
