CREATE TABLE page_tree (
    site_id BINARY(16) NOT NULL,
    translation_group_id BINARY(16) NOT NULL,
    parent_group_id BINARY(16),
    ordinal INT NOT NULL CHECK (ordinal >= 0),
    ancestry VARCHAR(400) CHARACTER SET ascii COLLATE ascii_bin NOT NULL CHECK (ancestry LIKE '/%/' OR ancestry = '/'),
    PRIMARY KEY (site_id, translation_group_id),
    KEY page_tree_parent_idx (site_id, parent_group_id, ordinal),
    KEY page_tree_ancestry_idx (site_id, ancestry),
    FOREIGN KEY (translation_group_id) REFERENCES translation_groups(translation_group_id),
    FOREIGN KEY (site_id, parent_group_id) REFERENCES page_tree(site_id, translation_group_id),
    CHECK ((parent_group_id IS NULL) = (ancestry = '/'))
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;
