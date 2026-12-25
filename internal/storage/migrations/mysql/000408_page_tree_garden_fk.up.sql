ALTER TABLE page_tree
    MODIFY COLUMN garden_id BINARY(16) NOT NULL,
    ADD KEY page_tree_garden_fk_idx (site_id, translation_group_id, garden_id),
    ADD CONSTRAINT page_tree_garden_fkey FOREIGN KEY (site_id, translation_group_id, garden_id)
        REFERENCES translation_groups(site_id, translation_group_id, garden_id);
