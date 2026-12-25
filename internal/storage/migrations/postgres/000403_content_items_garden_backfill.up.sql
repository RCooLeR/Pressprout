UPDATE content_items ci
SET garden_id = tg.garden_id
FROM translation_groups tg
WHERE tg.translation_group_id = ci.translation_group_id AND tg.site_id = ci.site_id AND ci.garden_id IS NULL;
