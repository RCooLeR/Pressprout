CREATE TABLE IF NOT EXISTS site_section_types (
    site_id uuid NOT NULL,
    garden_id uuid NOT NULL,
    type_id uuid NOT NULL,
    section_key varchar(48) COLLATE "C" NOT NULL,
    CONSTRAINT site_section_types_pkey PRIMARY KEY (site_id, garden_id, type_id),
    CONSTRAINT site_section_types_garden_section_fkey FOREIGN KEY (site_id, garden_id, section_key) REFERENCES site_sections(site_id, garden_id, section_key) ON DELETE CASCADE,
    FOREIGN KEY (type_id, site_id) REFERENCES content_types(type_id, site_id)
);
CREATE INDEX IF NOT EXISTS site_section_types_section_idx ON site_section_types(site_id, garden_id, section_key);
