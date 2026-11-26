CREATE TABLE preview_grants (
site_id BINARY(16) NOT NULL,
session_digest BINARY(32) NOT NULL,
token_digest BINARY(32) NOT NULL,
preview_id BINARY(16) NOT NULL,
content_id BINARY(16) NOT NULL,
revision BIGINT NOT NULL CHECK (revision > 0),
locale VARCHAR(64) COLLATE utf8mb4_bin NOT NULL,
theme_generation BIGINT NOT NULL CHECK (theme_generation >= 0),
theme_id VARCHAR(128) NOT NULL,
theme_version VARCHAR(128) NOT NULL,
theme_digest VARCHAR(64) NOT NULL,
expires_at DATETIME(6) NOT NULL,
PRIMARY KEY (site_id, session_digest, token_digest),
UNIQUE (site_id, token_digest),
UNIQUE (site_id, preview_id),
FOREIGN KEY (site_id, session_digest) REFERENCES user_sessions(site_id, token_digest) ON DELETE CASCADE,
FOREIGN KEY (content_id, revision) REFERENCES article_revisions(content_id, revision) ON DELETE CASCADE
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;
