CREATE TABLE reading_posts_pages (
site_id BINARY(16) NOT NULL,
host_id BINARY(16) NOT NULL,
locale VARCHAR(35) NOT NULL,
content_id BINARY(16) NOT NULL,
PRIMARY KEY (site_id,host_id,locale),
FOREIGN KEY (site_id,host_id) REFERENCES reading_settings(site_id,host_id) ON DELETE CASCADE
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;
