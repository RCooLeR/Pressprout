CREATE TABLE download_terms_acceptances (
site_id BINARY(16) NOT NULL,
package_id BINARY(16) NOT NULL,
grant_id BINARY(16) NOT NULL,
version BIGINT NOT NULL CHECK (version>0),
accepted_at DATETIME(6) NOT NULL,
PRIMARY KEY (site_id,package_id,version,grant_id),
FOREIGN KEY (site_id,package_id,grant_id) REFERENCES download_grants(site_id,package_id,grant_id),
FOREIGN KEY (site_id,package_id,version) REFERENCES download_package_terms(site_id,package_id,version)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;
