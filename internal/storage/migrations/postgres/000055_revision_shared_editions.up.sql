CREATE TABLE revision_shared_editions (
content_id UUID NOT NULL,
revision BIGINT NOT NULL CHECK (revision>0),
edition_id UUID NOT NULL,
PRIMARY KEY (content_id,revision),
FOREIGN KEY (content_id,revision) REFERENCES article_revisions(content_id,revision),
FOREIGN KEY (edition_id) REFERENCES shared_field_editions(edition_id)
);
