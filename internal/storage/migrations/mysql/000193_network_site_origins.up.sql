CREATE TABLE network_site_origins (
origin VARCHAR(267) CHARACTER SET ascii COLLATE ascii_bin PRIMARY KEY,
primary_site_id BINARY(16) NOT NULL,
site_id BINARY(16) NOT NULL,
origin_role VARCHAR(8) NOT NULL CHECK ((origin_role='public' AND OCTET_LENGTH(origin_role)=6) OR (origin_role='desk' AND OCTET_LENGTH(origin_role)=4)),
UNIQUE (primary_site_id,site_id,origin_role),
FOREIGN KEY (primary_site_id,site_id) REFERENCES network_sites(primary_site_id,site_id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;
