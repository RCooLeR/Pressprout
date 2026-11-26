CREATE TABLE network_sites (
primary_site_id BINARY(16) NOT NULL,
site_id BINARY(16) NOT NULL,
host_id BINARY(16) NOT NULL,
display_name VARCHAR(120) NOT NULL,
version BIGINT NOT NULL CHECK (version>0),
PRIMARY KEY (primary_site_id,site_id),
UNIQUE (primary_site_id,host_id),
FOREIGN KEY (primary_site_id) REFERENCES network_directory(primary_site_id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;
