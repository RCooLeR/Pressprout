DROP INDEX site_section_types_section_idx;
ALTER TABLE site_section_types
    ALTER COLUMN garden_id SET NOT NULL,
    DROP CONSTRAINT site_section_types_pkey,
    ADD CONSTRAINT site_section_types_pkey PRIMARY KEY (site_id, garden_id, type_id),
    ADD CONSTRAINT site_section_types_garden_section_fkey FOREIGN KEY (site_id, garden_id, section_key) REFERENCES site_sections(site_id, garden_id, section_key) ON DELETE CASCADE;
CREATE INDEX site_section_types_section_idx ON site_section_types(site_id, garden_id, section_key);
