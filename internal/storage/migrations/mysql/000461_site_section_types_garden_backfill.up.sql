UPDATE site_section_types t
JOIN site_sections s ON s.site_id = t.site_id AND s.section_key = t.section_key
SET t.garden_id = s.garden_id
WHERE t.garden_id IS NULL;
