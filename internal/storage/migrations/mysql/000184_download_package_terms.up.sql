CREATE TABLE download_package_terms (
site_id BINARY(16) NOT NULL,
package_id BINARY(16) NOT NULL,
version BIGINT NOT NULL CHECK (version>0),
terms_text TEXT NOT NULL CHECK (OCTET_LENGTH(terms_text)<=16384),
PRIMARY KEY (site_id,package_id,version),
FOREIGN KEY (site_id,package_id) REFERENCES download_packages(site_id,package_id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;
