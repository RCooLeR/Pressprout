-- require_no_subgarden_site_section_types
ALTER TABLE site_section_types
    DROP FOREIGN KEY site_section_types_ibfk_1,
    DROP PRIMARY KEY,
    DROP KEY site_section_types_section_idx,
    ADD PRIMARY KEY (site_id, type_id),
    ADD KEY site_section_types_section_idx (site_id, section_key),
    MODIFY COLUMN garden_id BINARY(16) NULL;
