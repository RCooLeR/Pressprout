ALTER TABLE site_section_types ADD CONSTRAINT site_section_types_site_id_section_key_fkey FOREIGN KEY (site_id, section_key) REFERENCES site_sections(site_id, section_key) ON DELETE CASCADE;
