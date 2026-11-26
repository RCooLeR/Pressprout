ALTER TABLE published_items ADD COLUMN wordpress_feed_member BOOLEAN NOT NULL DEFAULT TRUE CHECK (wordpress_feed_member IN (0,1));
