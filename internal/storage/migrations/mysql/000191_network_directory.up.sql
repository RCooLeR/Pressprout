CREATE TABLE network_directory (
primary_site_id BINARY(16) PRIMARY KEY,
operator_id BINARY(16),
FOREIGN KEY (primary_site_id,operator_id) REFERENCES site_users(site_id,user_id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;
