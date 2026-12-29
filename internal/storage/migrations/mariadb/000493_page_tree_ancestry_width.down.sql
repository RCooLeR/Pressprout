-- require_short_page_tree_ancestry
ALTER TABLE page_tree
    MODIFY COLUMN ancestry VARCHAR(400) CHARACTER SET ascii COLLATE ascii_bin NOT NULL CHECK (ancestry LIKE '/%/' OR ancestry = '/');
