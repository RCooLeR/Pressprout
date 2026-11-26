CREATE TABLE discussion_moderation_audit (
site_id BINARY(16) NOT NULL,
content_id BINARY(16) NOT NULL,
comment_id BINARY(16) NOT NULL,
version BIGINT NOT NULL CHECK (version > 1),
actor_id BINARY(16) NOT NULL,
previous_status VARBINARY(16) NOT NULL CHECK (previous_status IN ('approved','pending','trash','spam','post_trashed')),
status VARBINARY(16) NOT NULL CHECK (status IN ('approved','pending','trash','spam')),
created_at DATETIME(6) NOT NULL,
PRIMARY KEY (site_id, content_id, comment_id, version),
FOREIGN KEY (site_id, content_id, comment_id) REFERENCES discussion_comments(site_id, content_id, comment_id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;
