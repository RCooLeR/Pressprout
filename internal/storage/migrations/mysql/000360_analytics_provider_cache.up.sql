CREATE TABLE IF NOT EXISTS analytics_provider_cache (
    site_id BINARY(16) NOT NULL,
    provider VARCHAR(64) NOT NULL,
    report_key VARCHAR(64) NOT NULL,
    range_key VARCHAR(64) NOT NULL,
    payload_json MEDIUMTEXT NOT NULL,
    fetched_at DATETIME(6) NOT NULL,
    expires_at DATETIME(6) NOT NULL,
    PRIMARY KEY (site_id, provider, report_key, range_key)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;
