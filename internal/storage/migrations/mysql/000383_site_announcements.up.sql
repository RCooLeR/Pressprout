CREATE TABLE site_announcements (
    site_id BINARY(16) NOT NULL,
    version BIGINT NOT NULL,
    items MEDIUMTEXT NOT NULL,
    PRIMARY KEY (site_id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;
