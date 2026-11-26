CREATE TABLE preview_grants (
site_id UUID NOT NULL,
session_digest BYTEA NOT NULL,
token_digest BYTEA NOT NULL CHECK (octet_length(token_digest) = 32),
preview_id UUID NOT NULL,
content_id UUID NOT NULL,
revision BIGINT NOT NULL CHECK (revision > 0),
locale VARCHAR(64) COLLATE "C" NOT NULL,
theme_generation BIGINT NOT NULL CHECK (theme_generation >= 0),
theme_id VARCHAR(128) COLLATE "C" NOT NULL,
theme_version VARCHAR(128) COLLATE "C" NOT NULL,
theme_digest VARCHAR(64) NOT NULL,
expires_at TIMESTAMPTZ NOT NULL,
PRIMARY KEY (site_id, session_digest, token_digest),
UNIQUE (site_id, token_digest),
UNIQUE (site_id, preview_id),
FOREIGN KEY (site_id, session_digest) REFERENCES user_sessions(site_id, token_digest) ON DELETE CASCADE,
FOREIGN KEY (content_id, revision) REFERENCES article_revisions(content_id, revision) ON DELETE CASCADE
);
