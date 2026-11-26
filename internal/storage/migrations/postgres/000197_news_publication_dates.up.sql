CREATE TABLE news_publication_dates (
site_id UUID NOT NULL,
content_id UUID NOT NULL,
first_public_at TIMESTAMP(6) WITH TIME ZONE,
PRIMARY KEY (site_id,content_id),
CONSTRAINT news_publication_date_idx UNIQUE (site_id,first_public_at,content_id),
FOREIGN KEY (content_id,site_id) REFERENCES content_items(content_id,site_id)
);
