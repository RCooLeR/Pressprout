CREATE TABLE IF NOT EXISTS site_geoip_settings (
    site_id BINARY(16) NOT NULL,
    auto_update BOOLEAN NOT NULL DEFAULT FALSE,
    account_id VARCHAR(32) NOT NULL DEFAULT '',
    edition VARCHAR(64) NOT NULL DEFAULT 'GeoLite2-City',
    interval_hours INT NOT NULL DEFAULT 6,
    version BIGINT NOT NULL DEFAULT 1,
    updated_at DATETIME(6) NOT NULL,
    PRIMARY KEY (site_id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;
