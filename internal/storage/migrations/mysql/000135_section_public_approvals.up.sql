CREATE TABLE section_public_approvals (
site_id BINARY(16) NOT NULL,
content_id BINARY(16) NOT NULL,
revision BIGINT NOT NULL,
publisher_id BINARY(16) NOT NULL,
approved_at DATETIME(6) NOT NULL,
PRIMARY KEY (site_id,content_id,revision),
FOREIGN KEY (content_id,site_id) REFERENCES content_items(content_id,site_id),
FOREIGN KEY (content_id,revision) REFERENCES article_revisions(content_id,revision),
CHECK (revision>0)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;
