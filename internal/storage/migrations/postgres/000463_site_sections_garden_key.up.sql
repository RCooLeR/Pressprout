ALTER TABLE site_sections
    ALTER COLUMN garden_id SET NOT NULL,
    DROP CONSTRAINT site_sections_pkey,
    ADD CONSTRAINT site_sections_pkey PRIMARY KEY (site_id, garden_id, section_key);
