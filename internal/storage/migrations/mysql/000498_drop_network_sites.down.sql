CREATE TABLE IF NOT EXISTS network_sites (
    primary_site_id BINARY(16) NOT NULL,
    site_id BINARY(16) NOT NULL,
    host_id BINARY(16) NOT NULL,
    display_name VARCHAR(120) NOT NULL,
    version BIGINT NOT NULL,
    PRIMARY KEY (primary_site_id, site_id),
    UNIQUE KEY primary_site_id (primary_site_id, host_id),
    CONSTRAINT network_sites_ibfk_1 FOREIGN KEY (primary_site_id) REFERENCES network_directory(primary_site_id),
    CONSTRAINT network_sites_chk_1 CHECK (version > 0)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;
