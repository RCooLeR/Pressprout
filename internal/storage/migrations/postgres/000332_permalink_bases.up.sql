CREATE TABLE site_permalink_settings (
    site_id UUID PRIMARY KEY REFERENCES sites(site_id) ON DELETE CASCADE,
    category_base TEXT NOT NULL DEFAULT '',
    tag_base TEXT NOT NULL DEFAULT '',
    search_base TEXT NOT NULL DEFAULT '',
    feed_base TEXT NOT NULL DEFAULT '',
    version BIGINT NOT NULL DEFAULT 1,
    updated_at TIMESTAMPTZ NOT NULL
);
