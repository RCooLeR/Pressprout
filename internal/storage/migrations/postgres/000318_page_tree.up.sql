-- The page tree is shared by every language of a translation group: the
-- parent belongs to the group. ancestry lists the ancestors' group IDs from the
-- top ("/<top>/.../<parent>/", "/" at the top level), so the ancestors and a
-- subtree are one indexed read without recursive queries.
CREATE TABLE page_tree (
    site_id UUID NOT NULL,
    translation_group_id UUID NOT NULL,
    parent_group_id UUID,
    ordinal INTEGER NOT NULL CHECK (ordinal >= 0),
    ancestry VARCHAR(400) COLLATE "C" NOT NULL CHECK (ancestry LIKE '/%/' OR ancestry = '/'),
    PRIMARY KEY (site_id, translation_group_id),
    FOREIGN KEY (translation_group_id) REFERENCES translation_groups(translation_group_id),
    FOREIGN KEY (site_id, parent_group_id) REFERENCES page_tree(site_id, translation_group_id),
    CHECK (parent_group_id IS NULL OR parent_group_id <> translation_group_id),
    CHECK ((parent_group_id IS NULL) = (ancestry = '/'))
);
CREATE INDEX page_tree_parent_idx ON page_tree(site_id, parent_group_id, ordinal);
CREATE INDEX page_tree_ancestry_idx ON page_tree(site_id, ancestry);
