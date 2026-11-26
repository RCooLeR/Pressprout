CREATE TABLE site_installation (
singleton INTEGER PRIMARY KEY CHECK (singleton=1),
site_id BINARY(16) NOT NULL,
host_id BINARY(16) NOT NULL,
post_type_id BINARY(16) NOT NULL,
page_type_id BINARY(16) NOT NULL
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;
