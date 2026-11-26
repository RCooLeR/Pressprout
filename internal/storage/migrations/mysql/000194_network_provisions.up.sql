CREATE TABLE network_provisions (
primary_site_id BINARY(16) NOT NULL,
provision_key VARCHAR(48) CHARACTER SET ascii COLLATE ascii_bin NOT NULL,
site_id BINARY(16) NOT NULL,
completed BOOLEAN NOT NULL DEFAULT FALSE,
destination_fingerprint VARBINARY(32) CHECK (destination_fingerprint IS NULL OR OCTET_LENGTH(destination_fingerprint)=32),
PRIMARY KEY (primary_site_id,provision_key),
UNIQUE (primary_site_id,site_id),
UNIQUE (primary_site_id,destination_fingerprint),
FOREIGN KEY (primary_site_id,site_id) REFERENCES network_sites(primary_site_id,site_id),
CHECK (NOT completed OR destination_fingerprint IS NOT NULL)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;
