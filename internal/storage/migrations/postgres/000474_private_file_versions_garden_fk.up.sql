ALTER TABLE private_file_versions
    ALTER COLUMN garden_id SET NOT NULL,
    ADD CONSTRAINT private_file_versions_garden_fkey FOREIGN KEY (site_id, garden_id) REFERENCES gardens(site_id, garden_id);
CREATE INDEX private_file_garden_idx ON private_file_versions (site_id, garden_id, version_id);
