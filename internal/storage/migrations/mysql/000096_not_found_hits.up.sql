CREATE TABLE not_found_hits (
    site_id BINARY(16) NOT NULL,
    host_id BINARY(16) NOT NULL,
    utc_day INTEGER NOT NULL,
    normalized_path VARBINARY(512) NOT NULL,
    hits BIGINT NOT NULL,
    last_seen DATETIME(6) NOT NULL,
    PRIMARY KEY (site_id,host_id,utc_day,normalized_path),
    FOREIGN KEY (site_id,utc_day,host_id) REFERENCES not_found_days(site_id,utc_day,host_id) ON DELETE CASCADE
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;
