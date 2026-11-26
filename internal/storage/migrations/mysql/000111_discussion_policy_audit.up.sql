CREATE TABLE discussion_policy_audit (
site_id BINARY(16) NOT NULL,
content_id BINARY(16) NOT NULL,
version BIGINT NOT NULL CHECK (version > 0),
actor_id BINARY(16) NOT NULL,
previous_comments_open BOOLEAN NOT NULL,
comments_open BOOLEAN NOT NULL,
created_at DATETIME(6) NOT NULL,
PRIMARY KEY (site_id, content_id, version),
FOREIGN KEY (site_id, content_id) REFERENCES discussion_policies(site_id, content_id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;
