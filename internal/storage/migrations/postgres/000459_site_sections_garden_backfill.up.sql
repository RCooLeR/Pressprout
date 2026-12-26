UPDATE site_sections s
SET garden_id = COALESCE((
    SELECT CASE WHEN g.main_slot = 1 THEN '00000000-0000-0000-0000-000000000000'::uuid ELSE pt.garden_id END
    FROM page_tree pt
    LEFT JOIN gardens g ON g.site_id = pt.site_id AND g.garden_id = pt.garden_id
    WHERE pt.site_id = s.site_id AND pt.translation_group_id = s.root_group_id
), '00000000-0000-0000-0000-000000000000'::uuid)
WHERE s.garden_id IS NULL;
