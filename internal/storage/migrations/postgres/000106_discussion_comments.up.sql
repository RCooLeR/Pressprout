CREATE TABLE discussion_comments (
site_id UUID NOT NULL,
content_id UUID NOT NULL,
comment_id UUID NOT NULL,
parent_id UUID,
status VARCHAR(16) COLLATE "C" NOT NULL CHECK (status IN ('approved','pending','trash','spam','post_trashed')),
kind VARCHAR(16) COLLATE "C" NOT NULL CHECK (kind IN ('comment','pingback','trackback')),
author_name TEXT NOT NULL,
body TEXT NOT NULL,
created_at TIMESTAMPTZ NOT NULL,
version BIGINT NOT NULL CHECK (version > 0),
locally_moderated BOOLEAN NOT NULL DEFAULT FALSE,
source_key VARCHAR(128) COLLATE "C",
source_post_id BIGINT,
source_comment_id BIGINT,
source_fingerprint BYTEA CHECK (octet_length(source_fingerprint) = 32),
PRIMARY KEY (site_id, content_id, comment_id),
UNIQUE (site_id, source_key, source_comment_id),
FOREIGN KEY (content_id, site_id) REFERENCES content_items(content_id, site_id),
FOREIGN KEY (site_id, content_id, parent_id) REFERENCES discussion_comments(site_id, content_id, comment_id),
FOREIGN KEY (site_id, source_key, source_post_id) REFERENCES wordpress_import_items(site_id, source_key, external_id),
CHECK (parent_id IS NULL OR parent_id <> comment_id),
CHECK ((source_key IS NULL AND source_post_id IS NULL AND source_comment_id IS NULL AND source_fingerprint IS NULL) OR
(source_key IS NOT NULL AND source_post_id IS NOT NULL AND source_post_id > 0 AND source_comment_id IS NOT NULL AND source_comment_id > 0 AND source_fingerprint IS NOT NULL))
);
CREATE INDEX discussion_comments_list ON discussion_comments (site_id, content_id, created_at, comment_id);
CREATE INDEX discussion_comments_status_list ON discussion_comments (site_id, content_id, status, created_at, comment_id);
