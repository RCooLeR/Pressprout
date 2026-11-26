CREATE TABLE article_quality_policies (
site_id UUID NOT NULL,
content_id UUID NOT NULL,
version BIGINT NOT NULL CHECK (version>0),
review_due_at TIMESTAMPTZ,
source_content_id UUID,
source_revision BIGINT,
PRIMARY KEY (site_id,content_id),
FOREIGN KEY (content_id,site_id) REFERENCES content_items(content_id,site_id),
FOREIGN KEY (source_content_id,site_id) REFERENCES content_items(content_id,site_id),
FOREIGN KEY (source_content_id,source_revision) REFERENCES article_revisions(content_id,revision),
CHECK ((source_content_id IS NULL AND source_revision IS NULL)
    OR (source_content_id IS NOT NULL AND source_revision IS NOT NULL AND source_revision>0 AND source_content_id<>content_id))
);
