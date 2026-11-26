CREATE TABLE site_option_editions (
    site_id BINARY(16) NOT NULL,
    page_key VARCHAR(64) NOT NULL,
    locale VARCHAR(35) NOT NULL,
    version BIGINT NOT NULL CHECK (version>0),
    fields JSON NOT NULL,
    PRIMARY KEY (site_id,page_key,locale),
    FOREIGN KEY (site_id,page_key) REFERENCES site_option_pages(site_id,page_key)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;
