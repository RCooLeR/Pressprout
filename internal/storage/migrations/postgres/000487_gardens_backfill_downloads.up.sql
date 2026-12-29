INSERT INTO gardens (site_id, garden_id, garden_key, name, main_slot, parent_garden_id, address, segments_before_language, state, all_types, version, updated_by, updated_at)
SELECT DISTINCT p.site_id, p.site_id, 'main', 'Main', 1, NULL::uuid, '', 0, 'open', TRUE, 1, NULL::uuid, NOW()
FROM download_packages p
WHERE NOT EXISTS (SELECT 1 FROM gardens g WHERE g.site_id = p.site_id AND g.main_slot = 1)
ON CONFLICT DO NOTHING;
