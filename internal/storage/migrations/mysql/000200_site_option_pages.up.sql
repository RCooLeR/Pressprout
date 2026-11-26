CREATE TABLE site_option_pages (
    site_id BINARY(16) NOT NULL,
    page_key VARCHAR(64) NOT NULL,
    title VARCHAR(160) NOT NULL,
    version BIGINT NOT NULL CHECK (version>0),
    definition JSON NOT NULL,
    PRIMARY KEY (site_id,page_key)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;
