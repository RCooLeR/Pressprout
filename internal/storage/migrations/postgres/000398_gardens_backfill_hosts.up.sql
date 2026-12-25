INSERT INTO gardens (site_id, garden_id, garden_key, name, main_slot, parent_garden_id, address, segments_before_language, state, all_types, version, updated_by, updated_at)
SELECT
    ranked.site_id,
    ranked.host_id,
    CASE WHEN ranked.has_main = 0 AND ranked.rn = 1 THEN 'main' ELSE 'host-' || replace(ranked.host_id::text, '-', '') END,
    CASE WHEN ranked.has_main = 0 AND ranked.rn = 1 THEN 'Main' ELSE 'Host ' || left(ranked.host_id::text, 8) END,
    CASE WHEN ranked.has_main = 0 AND ranked.rn = 1 THEN 1 ELSE NULL END,
    NULL,
    '',
    0,
    CASE WHEN ranked.has_main = 0 AND ranked.rn = 1 THEN 'open' ELSE 'separate' END,
    TRUE,
    1,
    NULL,
    CURRENT_TIMESTAMP
FROM (
    SELECT
        h.site_id,
        h.host_id,
        CASE WHEN m.garden_id IS NULL THEN 0 ELSE 1 END AS has_main,
        ROW_NUMBER() OVER (PARTITION BY h.site_id ORDER BY h.host_id) AS rn
    FROM (
        SELECT site_id, host_id FROM reading_settings
        UNION
        SELECT site_id, host_id FROM published_items
        UNION
        SELECT site_id, host_id FROM routes
        UNION
        SELECT tg.site_id, tg.site_id AS host_id FROM translation_groups tg
        WHERE NOT EXISTS (SELECT 1 FROM reading_settings r WHERE r.site_id = tg.site_id)
          AND NOT EXISTS (SELECT 1 FROM published_items p WHERE p.site_id = tg.site_id)
          AND NOT EXISTS (SELECT 1 FROM routes rt WHERE rt.site_id = tg.site_id)
          AND NOT EXISTS (SELECT 1 FROM gardens g WHERE g.site_id = tg.site_id)
    ) h
    LEFT JOIN gardens existing ON existing.site_id = h.site_id AND existing.garden_id = h.host_id
    LEFT JOIN gardens m ON m.site_id = h.site_id AND m.main_slot = 1
    WHERE existing.garden_id IS NULL
) ranked
ON CONFLICT DO NOTHING;
