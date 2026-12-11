CREATE TABLE IF NOT EXISTS analytics_provider_cache (
    site_id UUID NOT NULL,
    provider VARCHAR(64) NOT NULL,
    report_key VARCHAR(64) NOT NULL,
    range_key VARCHAR(64) NOT NULL,
    payload_json TEXT NOT NULL,
    fetched_at TIMESTAMPTZ NOT NULL,
    expires_at TIMESTAMPTZ NOT NULL,
    PRIMARY KEY (site_id, provider, report_key, range_key)
);
