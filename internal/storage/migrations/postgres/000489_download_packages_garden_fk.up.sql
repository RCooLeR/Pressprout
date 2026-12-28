ALTER TABLE download_packages
    ALTER COLUMN garden_id SET NOT NULL,
    ADD CONSTRAINT download_packages_garden_fkey FOREIGN KEY (site_id, garden_id) REFERENCES gardens(site_id, garden_id);
CREATE INDEX download_packages_garden_idx ON download_packages (site_id, garden_id, package_id);
