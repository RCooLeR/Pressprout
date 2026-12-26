UPDATE site_section_types t
SET garden_id = s.garden_id
FROM site_sections s
WHERE s.site_id = t.site_id AND s.section_key = t.section_key AND t.garden_id IS NULL;
