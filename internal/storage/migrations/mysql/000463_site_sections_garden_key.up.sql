ALTER TABLE site_sections
    MODIFY COLUMN garden_id BINARY(16) NOT NULL,
    DROP PRIMARY KEY,
    ADD PRIMARY KEY (site_id, garden_id, section_key);
