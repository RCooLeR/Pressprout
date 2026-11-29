CREATE TABLE analytics_article_days (
    site_id BINARY(16) NOT NULL,
    utc_day INTEGER NOT NULL,
    host_id BINARY(16) NOT NULL,
    content_id BINARY(16) NOT NULL,
    locale VARBINARY(35) NOT NULL,
    views BIGINT NOT NULL CHECK (views > 0),
    PRIMARY KEY (site_id,utc_day,host_id,content_id),
    UNIQUE (site_id,content_id,utc_day,host_id),
    FOREIGN KEY (site_id,utc_day,host_id) REFERENCES analytics_days(site_id,utc_day,host_id) ON DELETE CASCADE
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;
