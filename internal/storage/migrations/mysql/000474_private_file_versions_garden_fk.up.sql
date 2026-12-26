ALTER TABLE private_file_versions
    MODIFY COLUMN garden_id BINARY(16) NOT NULL,
    ADD KEY private_file_garden_idx (site_id, garden_id, version_id),
    ADD CONSTRAINT private_file_versions_garden_fkey FOREIGN KEY (site_id, garden_id) REFERENCES gardens(site_id, garden_id);
