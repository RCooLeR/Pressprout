CREATE TABLE analytics_announcement_days (
    site_id BINARY(16) NOT NULL,
    announcement_id BINARY(16) NOT NULL,
    utc_day INT NOT NULL,
    views BIGINT NOT NULL,
    clicks BIGINT NOT NULL,
    dismissals BIGINT NOT NULL,
    PRIMARY KEY (site_id, announcement_id, utc_day),
    KEY analytics_announcement_day_idx (site_id, utc_day, announcement_id),
    FOREIGN KEY (site_id, announcement_id) REFERENCES announcement_statistics(site_id, announcement_id) ON DELETE CASCADE
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;
