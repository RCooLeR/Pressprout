ALTER TABLE reading_settings
    ADD COLUMN feed_items INTEGER NOT NULL DEFAULT 20 CHECK (feed_items BETWEEN 1 AND 100),
    ADD COLUMN feed_content VARCHAR(7) COLLATE "C" NOT NULL DEFAULT 'links' CHECK (feed_content IN ('links','excerpt','full'));
