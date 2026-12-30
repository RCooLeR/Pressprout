CREATE TABLE IF NOT EXISTS network_provisions (
    primary_site_id BINARY(16) NOT NULL,
    provision_key VARCHAR(48) CHARACTER SET ascii COLLATE ascii_bin NOT NULL,
    site_id BINARY(16) NOT NULL,
    completed BOOLEAN NOT NULL DEFAULT FALSE,
    destination_fingerprint VARBINARY(32) DEFAULT NULL,
    awaiting_routing BOOLEAN NOT NULL DEFAULT FALSE,
    PRIMARY KEY (primary_site_id, provision_key),
    UNIQUE KEY primary_site_id (primary_site_id, site_id),
    UNIQUE KEY primary_site_id_2 (primary_site_id, destination_fingerprint),
    CONSTRAINT network_provisions_ibfk_1 FOREIGN KEY (primary_site_id, site_id) REFERENCES network_sites(primary_site_id, site_id),
    CONSTRAINT network_provisions_chk_1 CHECK (destination_fingerprint IS NULL OR LENGTH(destination_fingerprint) = 32),
    CONSTRAINT network_provisions_chk_2 CHECK (NOT completed OR destination_fingerprint IS NOT NULL)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;
