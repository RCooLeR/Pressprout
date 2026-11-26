INSERT INTO reference_usage_rebuilds (site_id) SELECT DISTINCT site_id FROM content_items;
