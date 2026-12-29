DO $$ BEGIN
    IF EXISTS (SELECT 1 FROM reading_settings WHERE jsonb_array_length(locales) > 32 OR posts_per_page > 100 OR feed_items > 100) THEN
        RAISE EXCEPTION 'reduce reading_settings locales to 32 and posts_per_page/feed_items to 100 before downgrading';
    END IF;
END $$;
ALTER TABLE reading_settings
    DROP CONSTRAINT reading_settings_locales_check,
    DROP CONSTRAINT reading_settings_posts_per_page_check,
    DROP CONSTRAINT reading_settings_feed_items_check,
    ADD CONSTRAINT reading_settings_locales_check CHECK (jsonb_typeof(locales) = 'array' AND jsonb_array_length(locales) BETWEEN 1 AND 32),
    ADD CONSTRAINT reading_settings_posts_per_page_check CHECK (posts_per_page BETWEEN 1 AND 100),
    ADD CONSTRAINT reading_settings_feed_items_check CHECK (feed_items BETWEEN 1 AND 100);
