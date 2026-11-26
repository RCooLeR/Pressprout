CREATE TABLE article_seo_focus (
site_id BINARY(16) NOT NULL,
content_id BINARY(16) NOT NULL,
version BIGINT NOT NULL CHECK (version>0),
phrases JSON NOT NULL CHECK (JSON_TYPE(phrases)='ARRAY' AND JSON_LENGTH(phrases)<=6),
PRIMARY KEY (site_id,content_id),
FOREIGN KEY (content_id,site_id) REFERENCES content_items(content_id,site_id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;
