CREATE TABLE discussion_submission_receipts (
site_id BINARY(16) NOT NULL,
request_id BINARY(16) NOT NULL,
content_id BINARY(16) NOT NULL,
comment_id BINARY(16) NOT NULL,
payload_hash BINARY(32) NOT NULL,
PRIMARY KEY (site_id, request_id),
UNIQUE (site_id, content_id, payload_hash),
UNIQUE (site_id, content_id, comment_id),
FOREIGN KEY (site_id, content_id, comment_id) REFERENCES discussion_comments(site_id, content_id, comment_id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;
