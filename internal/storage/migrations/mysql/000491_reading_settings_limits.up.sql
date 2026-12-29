ALTER TABLE reading_settings
    DROP CHECK reading_settings_chk_2,
    DROP CHECK reading_settings_chk_3,
    DROP CHECK reading_settings_chk_4,
    ADD CONSTRAINT reading_settings_locales_chk CHECK (json_type(locales) = 'ARRAY' AND json_length(locales) BETWEEN 1 AND 100),
    ADD CONSTRAINT reading_settings_posts_per_page_chk CHECK (posts_per_page BETWEEN 1 AND 500),
    ADD CONSTRAINT reading_settings_feed_items_chk CHECK (feed_items BETWEEN 1 AND 500);
