CREATE TABLE download_package_files (
site_id BINARY(16) NOT NULL,
package_id BINARY(16) NOT NULL,
version_id BINARY(16) NOT NULL,
PRIMARY KEY (site_id,package_id,version_id),
FOREIGN KEY (site_id,package_id) REFERENCES download_packages(site_id,package_id),
FOREIGN KEY (site_id,version_id) REFERENCES private_file_versions(site_id,version_id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;
