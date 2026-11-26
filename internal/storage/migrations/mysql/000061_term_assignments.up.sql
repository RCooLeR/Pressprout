CREATE TABLE term_assignments (
site_id BINARY(16) NOT NULL,
content_id BINARY(16) NOT NULL,
revision BIGINT NOT NULL CHECK (revision>0),
term_id BINARY(16) NOT NULL,
PRIMARY KEY (content_id,revision,term_id),
FOREIGN KEY (content_id,revision) REFERENCES article_revisions(content_id,revision),
FOREIGN KEY (content_id,site_id) REFERENCES content_items(content_id,site_id),
FOREIGN KEY (site_id,term_id) REFERENCES taxonomy_terms(site_id,term_id),
KEY term_assignments_term (site_id,term_id,content_id,revision)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;
