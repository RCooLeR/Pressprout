ALTER TABLE site_section_types ADD CONSTRAINT site_section_types_ibfk_1 FOREIGN KEY (site_id, section_key) REFERENCES site_sections(site_id, section_key) ON DELETE CASCADE;
