CREATE TABLE download_package_files (
site_id UUID NOT NULL,
package_id UUID NOT NULL,
version_id UUID NOT NULL,
PRIMARY KEY (site_id,package_id,version_id),
FOREIGN KEY (site_id,package_id) REFERENCES download_packages(site_id,package_id),
FOREIGN KEY (site_id,version_id) REFERENCES private_file_versions(site_id,version_id)
);
