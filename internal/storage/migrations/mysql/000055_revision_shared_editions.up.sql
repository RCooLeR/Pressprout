CREATE TABLE revision_shared_editions (
content_id BINARY(16) NOT NULL,
revision BIGINT NOT NULL CHECK (revision>0),
edition_id BINARY(16) NOT NULL,
PRIMARY KEY (content_id,revision),
FOREIGN KEY (content_id,revision) REFERENCES article_revisions(content_id,revision),
FOREIGN KEY (edition_id) REFERENCES shared_field_editions(edition_id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;
