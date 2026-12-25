UPDATE translation_groups tg
SET tg.garden_id = COALESCE(
    (SELECT p.host_id
     FROM published_items p
     JOIN content_items ci ON ci.site_id = p.site_id AND ci.content_id = p.content_id
     WHERE ci.site_id = tg.site_id AND ci.translation_group_id = tg.translation_group_id
     ORDER BY p.host_id
     LIMIT 1),
    (SELECT g.garden_id FROM gardens g WHERE g.site_id = tg.site_id AND g.main_slot = 1)
)
WHERE tg.garden_id IS NULL;
