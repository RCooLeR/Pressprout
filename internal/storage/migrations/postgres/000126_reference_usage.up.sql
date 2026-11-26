CREATE TABLE revision_usage_sets (
site_id UUID NOT NULL,
content_id UUID NOT NULL,
revision BIGINT NOT NULL,
occurrence_count INTEGER NOT NULL CHECK (occurrence_count>0),
PRIMARY KEY (site_id,content_id,revision),
FOREIGN KEY (content_id,site_id) REFERENCES content_items(content_id,site_id) ON DELETE CASCADE,
FOREIGN KEY (content_id,revision) REFERENCES article_revisions(content_id,revision) ON DELETE CASCADE
);
