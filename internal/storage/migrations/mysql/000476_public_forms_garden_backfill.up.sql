UPDATE public_forms f
SET f.garden_id = (SELECT g.garden_id FROM gardens g WHERE g.site_id = f.site_id AND g.main_slot = 1)
WHERE f.garden_id IS NULL;
