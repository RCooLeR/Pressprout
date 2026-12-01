CREATE TABLE postmark_event_sources (
site_id UUID PRIMARY KEY,
generation BIGINT NOT NULL CHECK (generation>0),
enabled BOOLEAN NOT NULL,
server_id BIGINT NOT NULL CHECK (server_id>0),
stream VARCHAR(80) COLLATE "C" NOT NULL,
recipient_key_fingerprint CHAR(64) COLLATE "C" NOT NULL,
auth_fingerprint CHAR(64) COLLATE "C" NOT NULL,
updated_at TIMESTAMPTZ NOT NULL
);
