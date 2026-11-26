CREATE TABLE wordpress_revision_attribution (
content_id UUID NOT NULL,
revision BIGINT NOT NULL,
author_id UUID,
source_published_at TIMESTAMP(6) WITH TIME ZONE,
PRIMARY KEY (content_id,revision),
FOREIGN KEY (content_id,revision) REFERENCES article_revisions(content_id,revision) ON DELETE CASCADE,
CHECK (author_id IS NOT NULL OR source_published_at IS NOT NULL)
);
