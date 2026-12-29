ALTER TABLE page_tree
    MODIFY COLUMN ancestry VARCHAR(768) CHARACTER SET ascii COLLATE ascii_bin NOT NULL CHECK (ancestry LIKE '/%/' OR ancestry = '/');
