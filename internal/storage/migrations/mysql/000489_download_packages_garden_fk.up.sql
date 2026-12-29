ALTER TABLE download_packages
    MODIFY COLUMN garden_id BINARY(16) NOT NULL,
    ADD KEY download_packages_garden_idx (site_id, garden_id, package_id),
    ADD CONSTRAINT download_packages_garden_fkey FOREIGN KEY (site_id, garden_id) REFERENCES gardens(site_id, garden_id);
