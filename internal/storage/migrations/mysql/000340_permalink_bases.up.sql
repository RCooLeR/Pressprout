CREATE TABLE IF NOT EXISTS site_permalink_settings (
    site_id BINARY(16) NOT NULL,
    category_base VARCHAR(120) NOT NULL DEFAULT '',
    tag_base VARCHAR(120) NOT NULL DEFAULT '',
    search_base VARCHAR(120) NOT NULL DEFAULT '',
    feed_base VARCHAR(120) NOT NULL DEFAULT '',
    version BIGINT NOT NULL DEFAULT 1,
    updated_at DATETIME(6) NOT NULL,
    PRIMARY KEY (site_id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;
