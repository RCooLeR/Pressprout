CREATE TABLE discussion_submission_receipts (
site_id UUID NOT NULL,
request_id UUID NOT NULL,
content_id UUID NOT NULL,
comment_id UUID NOT NULL,
payload_hash BYTEA NOT NULL CHECK (octet_length(payload_hash) = 32),
PRIMARY KEY (site_id, request_id),
UNIQUE (site_id, content_id, payload_hash),
UNIQUE (site_id, content_id, comment_id),
FOREIGN KEY (site_id, content_id, comment_id) REFERENCES discussion_comments(site_id, content_id, comment_id)
);
