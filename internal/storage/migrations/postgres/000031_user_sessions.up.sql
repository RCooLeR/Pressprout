CREATE TABLE user_sessions (
site_id UUID NOT NULL,
user_id UUID NOT NULL,
token_digest BYTEA NOT NULL CHECK (octet_length(token_digest) = 32),
credential_version BIGINT NOT NULL CHECK (credential_version > 0),
expires_at TIMESTAMPTZ NOT NULL,
PRIMARY KEY (site_id, token_digest),
FOREIGN KEY (site_id, user_id) REFERENCES site_users(site_id, user_id) ON DELETE CASCADE
);
