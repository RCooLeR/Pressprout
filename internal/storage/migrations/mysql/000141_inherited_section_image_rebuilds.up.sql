INSERT INTO reference_usage_rebuilds (site_id)
SELECT DISTINCT site_id FROM revision_reference_uses WHERE target_revision>0
ON DUPLICATE KEY UPDATE after_content_id=NULL,after_revision=0;
