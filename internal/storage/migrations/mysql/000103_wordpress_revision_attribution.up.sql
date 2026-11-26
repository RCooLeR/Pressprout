CREATE TABLE wordpress_revision_attribution (
content_id BINARY(16) NOT NULL,
revision BIGINT NOT NULL,
author_id BINARY(16),
source_published_at DATETIME(6),
PRIMARY KEY (content_id,revision),
FOREIGN KEY (content_id,revision) REFERENCES article_revisions(content_id,revision) ON DELETE CASCADE,
CHECK (author_id IS NOT NULL OR source_published_at IS NOT NULL)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;
