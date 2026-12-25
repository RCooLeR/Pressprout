ALTER TABLE content_items
    ALTER COLUMN garden_id SET NOT NULL,
    ADD CONSTRAINT content_items_garden_fkey FOREIGN KEY (site_id, translation_group_id, garden_id)
        REFERENCES translation_groups(site_id, translation_group_id, garden_id) ON UPDATE CASCADE;
