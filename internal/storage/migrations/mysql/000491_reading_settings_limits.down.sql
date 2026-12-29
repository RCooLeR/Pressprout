-- require_legacy_reading_limits
ALTER TABLE reading_settings
    DROP CHECK reading_settings_locales_chk,
    DROP CHECK reading_settings_posts_per_page_chk,
    DROP CHECK reading_settings_feed_items_chk,
    ADD CONSTRAINT reading_settings_chk_2 CHECK (json_type(locales) = 'ARRAY' AND json_length(locales) BETWEEN 1 AND 32),
    ADD CONSTRAINT reading_settings_chk_3 CHECK (posts_per_page BETWEEN 1 AND 100),
    ADD CONSTRAINT reading_settings_chk_4 CHECK (feed_items BETWEEN 1 AND 100);
