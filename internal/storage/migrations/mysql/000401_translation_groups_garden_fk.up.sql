ALTER TABLE translation_groups
    MODIFY COLUMN garden_id BINARY(16) NOT NULL,
    ADD UNIQUE KEY translation_groups_garden_unique (site_id, translation_group_id, garden_id),
    ADD KEY translation_groups_garden_fk_idx (site_id, garden_id),
    ADD CONSTRAINT translation_groups_garden_fkey FOREIGN KEY (site_id, garden_id) REFERENCES gardens(site_id, garden_id);
