CREATE TABLE download_packages (
site_id BINARY(16) NOT NULL,
package_id BINARY(16) NOT NULL,
label VARCHAR(255) NOT NULL,
content_id BINARY(16),
publication_generation BIGINT,
expires_at DATETIME(6),
generation BIGINT NOT NULL CHECK (generation>0),
grant_quota BIGINT NOT NULL CHECK (grant_quota>=0),
grants_issued BIGINT NOT NULL CHECK (grants_issued>=0),
revoked BOOLEAN NOT NULL,
PRIMARY KEY (site_id,package_id),
FOREIGN KEY (content_id,site_id) REFERENCES content_items(content_id,site_id),
CHECK ((content_id IS NULL AND publication_generation IS NULL)
	OR (content_id IS NOT NULL AND publication_generation IS NOT NULL AND publication_generation>0))
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;
