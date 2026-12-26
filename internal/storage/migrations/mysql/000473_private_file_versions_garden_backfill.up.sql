UPDATE private_file_versions v
SET v.garden_id = (SELECT g.garden_id FROM gardens g WHERE g.site_id = v.site_id AND g.main_slot = 1)
WHERE v.garden_id IS NULL;
