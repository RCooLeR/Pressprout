ALTER TABLE page_tree
    ALTER COLUMN garden_id SET NOT NULL,
    ADD CONSTRAINT page_tree_garden_fkey FOREIGN KEY (site_id, translation_group_id, garden_id)
        REFERENCES translation_groups(site_id, translation_group_id, garden_id);
