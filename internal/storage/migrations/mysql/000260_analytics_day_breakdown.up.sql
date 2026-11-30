-- Listing pages (home, archives, term and type archives, the posts page) and referrer
-- categories. The referrer counters cover article and listing views alike.
ALTER TABLE analytics_days ADD COLUMN listing_views BIGINT NOT NULL DEFAULT 0 CHECK (listing_views >= 0),
    ADD COLUMN search_views BIGINT NOT NULL DEFAULT 0 CHECK (search_views >= 0),
    ADD COLUMN social_views BIGINT NOT NULL DEFAULT 0 CHECK (social_views >= 0);
