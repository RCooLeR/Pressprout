CREATE TABLE IF NOT EXISTS site_section_types (
    site_id BINARY(16) NOT NULL,
    garden_id BINARY(16) NOT NULL,
    type_id BINARY(16) NOT NULL,
    section_key VARCHAR(48) NOT NULL,
    PRIMARY KEY (site_id, garden_id, type_id),
    KEY site_section_types_section_idx (site_id, garden_id, section_key),
    CONSTRAINT site_section_types_ibfk_1 FOREIGN KEY (site_id, garden_id, section_key) REFERENCES site_sections(site_id, garden_id, section_key) ON DELETE CASCADE,
    CONSTRAINT site_section_types_ibfk_2 FOREIGN KEY (type_id, site_id) REFERENCES content_types(type_id, site_id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;
