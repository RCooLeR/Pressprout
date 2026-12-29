ALTER TABLE reading_settings
    DROP CONSTRAINT reading_settings_locales_check,
    DROP CONSTRAINT reading_settings_posts_per_page_check,
    DROP CONSTRAINT reading_settings_feed_items_check,
    ADD CONSTRAINT reading_settings_locales_check CHECK (jsonb_typeof(locales) = 'array' AND jsonb_array_length(locales) BETWEEN 1 AND 100),
    ADD CONSTRAINT reading_settings_posts_per_page_check CHECK (posts_per_page BETWEEN 1 AND 500),
    ADD CONSTRAINT reading_settings_feed_items_check CHECK (feed_items BETWEEN 1 AND 500);
