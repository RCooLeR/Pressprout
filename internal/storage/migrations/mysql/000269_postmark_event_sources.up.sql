CREATE TABLE postmark_event_sources (
site_id BINARY(16) PRIMARY KEY,
generation BIGINT NOT NULL CHECK (generation>0),
enabled BOOLEAN NOT NULL,
server_id BIGINT NOT NULL CHECK (server_id>0),
stream VARCHAR(80) CHARACTER SET ascii COLLATE ascii_bin NOT NULL,
recipient_key_fingerprint CHAR(64) CHARACTER SET ascii COLLATE ascii_bin NOT NULL,
auth_fingerprint CHAR(64) CHARACTER SET ascii COLLATE ascii_bin NOT NULL,
updated_at DATETIME(6) NOT NULL
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;
