UPDATE section_public_approvals p
SET p.garden_id = COALESCE(
    (SELECT i.garden_id FROM content_items i WHERE i.site_id = p.site_id AND i.content_id = p.content_id),
    (SELECT g.garden_id FROM gardens g WHERE g.site_id = p.site_id AND g.main_slot = 1)
)
WHERE p.garden_id IS NULL;
