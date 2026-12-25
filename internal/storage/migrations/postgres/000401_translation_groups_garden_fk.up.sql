ALTER TABLE translation_groups
    ALTER COLUMN garden_id SET NOT NULL,
    ADD CONSTRAINT translation_groups_garden_unique UNIQUE (site_id, translation_group_id, garden_id),
    ADD CONSTRAINT translation_groups_garden_fkey FOREIGN KEY (site_id, garden_id) REFERENCES gardens(site_id, garden_id);
