CREATE TABLE discussion_policies (
site_id UUID NOT NULL,
content_id UUID NOT NULL,
comments_open BOOLEAN NOT NULL,
PRIMARY KEY (site_id, content_id),
FOREIGN KEY (content_id, site_id) REFERENCES content_items(content_id, site_id)
);
