-- require_no_subgarden_site_sections
ALTER TABLE site_sections
    DROP PRIMARY KEY,
    ADD PRIMARY KEY (site_id, section_key),
    MODIFY COLUMN garden_id BINARY(16) NULL;
