CREATE TABLE IF NOT EXISTS network_site_origins (
    origin VARCHAR(267) CHARACTER SET ascii COLLATE ascii_bin NOT NULL,
    primary_site_id BINARY(16) NOT NULL,
    site_id BINARY(16) NOT NULL,
    origin_role VARCHAR(8) NOT NULL,
    PRIMARY KEY (origin),
    UNIQUE KEY primary_site_id (primary_site_id, site_id, origin_role),
    CONSTRAINT network_site_origins_ibfk_1 FOREIGN KEY (primary_site_id, site_id) REFERENCES network_sites(primary_site_id, site_id),
    CONSTRAINT network_site_origins_chk_1 CHECK ((origin_role = 'public' AND LENGTH(origin_role) = 6) OR (origin_role = 'desk' AND LENGTH(origin_role) = 4))
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;
