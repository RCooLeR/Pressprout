-- require_legacy_reading_limits
ALTER TABLE reading_settings
    MODIFY COLUMN locales LONGTEXT NOT NULL CHECK (json_type(locales) = 'ARRAY' AND json_length(locales) BETWEEN 1 AND 32),
    MODIFY COLUMN posts_per_page INT NOT NULL DEFAULT 20 CHECK (posts_per_page BETWEEN 1 AND 100),
    MODIFY COLUMN feed_items INT NOT NULL DEFAULT 20 CHECK (feed_items BETWEEN 1 AND 100);
