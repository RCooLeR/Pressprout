CREATE TABLE site_geoip_settings (
    site_id CHAR(36) NOT NULL,
    auto_update BOOLEAN NOT NULL DEFAULT FALSE,
    account_id VARCHAR(32) NOT NULL DEFAULT '',
    edition VARCHAR(64) NOT NULL DEFAULT 'GeoLite2-City',
    interval_hours INT NOT NULL DEFAULT 6,
    version BIGINT NOT NULL DEFAULT 1,
    updated_at DATETIME(6) NOT NULL,
    PRIMARY KEY (site_id),
    CONSTRAINT fk_site_geoip_settings_site FOREIGN KEY (site_id) REFERENCES sites(site_id) ON DELETE CASCADE
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci;
