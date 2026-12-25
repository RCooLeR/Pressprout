INSERT INTO gardens (site_id, garden_id, garden_key, name, main_slot, parent_garden_id, address, segments_before_language, state, all_types, version, updated_by, updated_at)
SELECT site_id, host_id, 'main', 'Main', 1, NULL, '', 0, 'open', TRUE, 1, NULL, CURRENT_TIMESTAMP
FROM site_installation
ON CONFLICT DO NOTHING;
