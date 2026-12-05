-- Articles of a claimed type belong to the site section even when they are
-- not in the page tree. A type belongs to at most one section.
CREATE TABLE site_section_types (
    site_id UUID NOT NULL,
    type_id UUID NOT NULL,
    section_key VARCHAR(48) COLLATE "C" NOT NULL,
    PRIMARY KEY (site_id, type_id),
    FOREIGN KEY (site_id, section_key) REFERENCES site_sections(site_id, section_key) ON DELETE CASCADE,
    FOREIGN KEY (type_id, site_id) REFERENCES content_types(type_id, site_id)
);
CREATE INDEX site_section_types_section_idx ON site_section_types(site_id, section_key);
