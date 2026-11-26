CREATE TABLE discussion_policies (
site_id BINARY(16) NOT NULL,
content_id BINARY(16) NOT NULL,
comments_open BOOLEAN NOT NULL,
PRIMARY KEY (site_id, content_id),
FOREIGN KEY (content_id, site_id) REFERENCES content_items(content_id, site_id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;
