CREATE TABLE IF NOT EXISTS site_permalink_settings (
    site_id UUID PRIMARY KEY,
    category_base TEXT NOT NULL DEFAULT '',
    tag_base TEXT NOT NULL DEFAULT '',
    search_base TEXT NOT NULL DEFAULT '',
    feed_base TEXT NOT NULL DEFAULT '',
    version BIGINT NOT NULL DEFAULT 1,
    updated_at TIMESTAMPTZ NOT NULL
);
