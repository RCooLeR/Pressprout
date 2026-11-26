CREATE TABLE article_seo_focus (
site_id UUID NOT NULL,
content_id UUID NOT NULL,
version BIGINT NOT NULL CHECK (version>0),
phrases JSONB NOT NULL CHECK (jsonb_typeof(phrases)='array' AND jsonb_array_length(phrases)<=6),
PRIMARY KEY (site_id,content_id),
FOREIGN KEY (content_id,site_id) REFERENCES content_items(content_id,site_id)
);
