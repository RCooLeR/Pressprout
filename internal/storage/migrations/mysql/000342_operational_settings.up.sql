CREATE TABLE site_operational_settings (
    site_id CHAR(36) NOT NULL,
    trusted_proxies VARCHAR(1024) NOT NULL DEFAULT '',
    client_ip_header VARCHAR(32) NOT NULL DEFAULT '',
    news_publication_name VARCHAR(120) NOT NULL DEFAULT '',
    search_fallback_locale VARCHAR(35) NOT NULL DEFAULT '',
    content_fallback_locale VARCHAR(35) NOT NULL DEFAULT '',
    trace_every INT NOT NULL DEFAULT 16,
    trace_retention_minutes INT NOT NULL DEFAULT 15,
    backup_allow_download BOOLEAN NOT NULL DEFAULT FALSE,
    version BIGINT NOT NULL DEFAULT 1,
    updated_at DATETIME(6) NOT NULL,
    PRIMARY KEY (site_id),
    CONSTRAINT fk_site_operational_settings_site FOREIGN KEY (site_id) REFERENCES sites(site_id) ON DELETE CASCADE
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci;
