INSERT IGNORE INTO gardens (site_id, garden_id, garden_key, name, main_slot, parent_garden_id, address, segments_before_language, state, all_types, version, updated_by, updated_at)
SELECT site_id, host_id, 'main', 'Main', 1, NULL, '', 0, 'open', 1, 1, NULL, UTC_TIMESTAMP(6)
FROM site_installation;
