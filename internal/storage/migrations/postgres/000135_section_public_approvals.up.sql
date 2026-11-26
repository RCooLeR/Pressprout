CREATE TABLE section_public_approvals (
site_id UUID NOT NULL,
content_id UUID NOT NULL,
revision BIGINT NOT NULL CHECK (revision>0),
publisher_id UUID NOT NULL,
approved_at TIMESTAMPTZ NOT NULL,
PRIMARY KEY (site_id,content_id,revision),
FOREIGN KEY (content_id,site_id) REFERENCES content_items(content_id,site_id),
FOREIGN KEY (content_id,revision) REFERENCES article_revisions(content_id,revision)
);
