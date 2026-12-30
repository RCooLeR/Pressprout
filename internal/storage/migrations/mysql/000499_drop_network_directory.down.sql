CREATE TABLE IF NOT EXISTS network_directory (
    primary_site_id BINARY(16) NOT NULL,
    operator_id BINARY(16) DEFAULT NULL,
    PRIMARY KEY (primary_site_id),
    KEY primary_site_id (primary_site_id, operator_id),
    CONSTRAINT network_directory_ibfk_1 FOREIGN KEY (primary_site_id, operator_id) REFERENCES site_users(site_id, user_id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;
