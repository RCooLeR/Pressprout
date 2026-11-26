CREATE TABLE discussion_moderation_audit (
site_id UUID NOT NULL,
content_id UUID NOT NULL,
comment_id UUID NOT NULL,
version BIGINT NOT NULL CHECK (version > 1),
actor_id UUID NOT NULL,
previous_status VARCHAR(16) COLLATE "C" NOT NULL CHECK (previous_status IN ('approved','pending','trash','spam','post_trashed')),
status VARCHAR(16) COLLATE "C" NOT NULL CHECK (status IN ('approved','pending','trash','spam')),
created_at TIMESTAMPTZ NOT NULL,
PRIMARY KEY (site_id, content_id, comment_id, version),
FOREIGN KEY (site_id, content_id, comment_id) REFERENCES discussion_comments(site_id, content_id, comment_id)
);
