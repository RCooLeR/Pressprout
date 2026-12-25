UPDATE content_items ci
JOIN translation_groups tg ON tg.translation_group_id = ci.translation_group_id AND tg.site_id = ci.site_id
SET ci.garden_id = tg.garden_id
WHERE ci.garden_id IS NULL;
