CREATE TABLE garden_former_addresses (
    site_id BINARY(16) NOT NULL,
    full_address VARCHAR(120) CHARACTER SET ascii COLLATE ascii_bin NOT NULL,
    garden_id BINARY(16) NOT NULL,
    segments_before_language SMALLINT NOT NULL,
    created_at DATETIME(6) NOT NULL,
    PRIMARY KEY (site_id, full_address),
    KEY garden_former_addresses_garden_idx (site_id, garden_id),
    CONSTRAINT garden_former_addresses_garden_fkey FOREIGN KEY (site_id, garden_id) REFERENCES gardens(site_id, garden_id) ON DELETE CASCADE,
    CONSTRAINT garden_former_addresses_seg_chk CHECK (segments_before_language BETWEEN 0 AND 2)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;
