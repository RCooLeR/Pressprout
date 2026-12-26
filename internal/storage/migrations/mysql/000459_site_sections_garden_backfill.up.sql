UPDATE site_sections s
LEFT JOIN page_tree pt ON pt.site_id = s.site_id AND pt.translation_group_id = s.root_group_id
LEFT JOIN gardens g ON g.site_id = pt.site_id AND g.garden_id = pt.garden_id
SET s.garden_id = CASE WHEN pt.garden_id IS NULL OR g.main_slot = 1 THEN UNHEX('00000000000000000000000000000000') ELSE pt.garden_id END
WHERE s.garden_id IS NULL;
