CREATE TABLE site_operational_settings (
    site_id UUID PRIMARY KEY REFERENCES sites(site_id) ON DELETE CASCADE,
    trusted_proxies TEXT NOT NULL DEFAULT '',
    client_ip_header TEXT NOT NULL DEFAULT '',
    news_publication_name TEXT NOT NULL DEFAULT '',
    search_fallback_locale TEXT NOT NULL DEFAULT '',
    content_fallback_locale TEXT NOT NULL DEFAULT '',
    trace_every INT NOT NULL DEFAULT 16,
    trace_retention_minutes INT NOT NULL DEFAULT 15,
    backup_allow_download BOOLEAN NOT NULL DEFAULT FALSE,
    version BIGINT NOT NULL DEFAULT 1,
    updated_at TIMESTAMPTZ NOT NULL
);
