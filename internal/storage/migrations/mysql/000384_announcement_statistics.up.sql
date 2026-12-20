CREATE TABLE announcement_statistics (
    site_id BINARY(16) NOT NULL,
    announcement_id BINARY(16) NOT NULL,
    views BIGINT NOT NULL,
    clicks BIGINT NOT NULL,
    dismissals BIGINT NOT NULL,
    viewers BIGINT NOT NULL,
    clickers BIGINT NOT NULL,
    dismissers BIGINT NOT NULL,
    PRIMARY KEY (site_id, announcement_id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;
