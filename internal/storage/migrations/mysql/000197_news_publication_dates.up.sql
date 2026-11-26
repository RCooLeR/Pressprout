CREATE TABLE news_publication_dates (
site_id BINARY(16) NOT NULL,
content_id BINARY(16) NOT NULL,
first_public_at DATETIME(6),
PRIMARY KEY (site_id,content_id),
INDEX news_publication_date_idx (site_id,first_public_at,content_id),
FOREIGN KEY (content_id,site_id) REFERENCES content_items(content_id,site_id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;
