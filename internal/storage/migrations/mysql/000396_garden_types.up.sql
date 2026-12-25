CREATE TABLE garden_types (
    site_id BINARY(16) NOT NULL,
    garden_id BINARY(16) NOT NULL,
    type_id BINARY(16) NOT NULL,
    PRIMARY KEY (site_id, garden_id, type_id),
    KEY garden_types_type_idx (type_id, site_id),
    CONSTRAINT garden_types_garden_fkey FOREIGN KEY (site_id, garden_id) REFERENCES gardens(site_id, garden_id) ON DELETE CASCADE,
    CONSTRAINT garden_types_type_fkey FOREIGN KEY (type_id, site_id) REFERENCES content_types(type_id, site_id) ON DELETE CASCADE
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;
