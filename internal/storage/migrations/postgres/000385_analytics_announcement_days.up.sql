CREATE TABLE analytics_announcement_days (
    site_id UUID NOT NULL,
    announcement_id UUID NOT NULL,
    utc_day INT NOT NULL,
    views BIGINT NOT NULL,
    clicks BIGINT NOT NULL,
    dismissals BIGINT NOT NULL,
    PRIMARY KEY (site_id, announcement_id, utc_day),
    FOREIGN KEY (site_id, announcement_id) REFERENCES announcement_statistics(site_id, announcement_id) ON DELETE CASCADE
);
CREATE INDEX analytics_announcement_day_idx ON analytics_announcement_days (site_id, utc_day, announcement_id);
