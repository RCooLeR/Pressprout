ALTER TABLE content_items
    MODIFY COLUMN garden_id BINARY(16) NOT NULL,
    ADD KEY content_items_garden_fk_idx (site_id, translation_group_id, garden_id),
    ADD CONSTRAINT content_items_garden_fkey FOREIGN KEY (site_id, translation_group_id, garden_id)
        REFERENCES translation_groups(site_id, translation_group_id, garden_id) ON UPDATE CASCADE;
