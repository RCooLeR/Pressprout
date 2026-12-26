ALTER TABLE site_section_types
    MODIFY COLUMN garden_id BINARY(16) NOT NULL,
    DROP PRIMARY KEY,
    DROP KEY site_section_types_section_idx,
    ADD PRIMARY KEY (site_id, garden_id, type_id),
    ADD KEY site_section_types_section_idx (site_id, garden_id, section_key),
    ADD CONSTRAINT site_section_types_ibfk_1 FOREIGN KEY (site_id, garden_id, section_key) REFERENCES site_sections(site_id, garden_id, section_key) ON DELETE CASCADE;
