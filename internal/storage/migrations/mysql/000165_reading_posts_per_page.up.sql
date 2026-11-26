ALTER TABLE reading_settings ADD COLUMN posts_per_page INTEGER NOT NULL DEFAULT 20 CHECK (posts_per_page BETWEEN 1 AND 100);
