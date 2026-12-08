CREATE TABLE site_geoip_settings (
    site_id UUID PRIMARY KEY REFERENCES sites(site_id) ON DELETE CASCADE,
    auto_update BOOLEAN NOT NULL DEFAULT FALSE,
    account_id TEXT NOT NULL DEFAULT '',
    edition TEXT NOT NULL DEFAULT 'GeoLite2-City',
    interval_hours INT NOT NULL DEFAULT 6,
    version BIGINT NOT NULL DEFAULT 1,
    updated_at TIMESTAMPTZ NOT NULL
);
