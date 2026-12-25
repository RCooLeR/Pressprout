UPDATE page_tree pt
JOIN translation_groups tg ON tg.translation_group_id = pt.translation_group_id AND tg.site_id = pt.site_id
SET pt.garden_id = tg.garden_id
WHERE pt.garden_id IS NULL;
