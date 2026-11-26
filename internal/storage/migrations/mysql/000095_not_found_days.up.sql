CREATE TABLE not_found_days (
    site_id BINARY(16) NOT NULL,
    host_id BINARY(16) NOT NULL,
    utc_day INTEGER NOT NULL,
    PRIMARY KEY (site_id,utc_day,host_id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;
