UPDATE page_tree pt
SET garden_id = tg.garden_id
FROM translation_groups tg
WHERE tg.translation_group_id = pt.translation_group_id AND tg.site_id = pt.site_id AND pt.garden_id IS NULL;
