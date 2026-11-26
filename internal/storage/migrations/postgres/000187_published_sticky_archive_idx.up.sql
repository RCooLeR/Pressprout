CREATE INDEX CONCURRENTLY published_sticky_archive_idx ON published_items(site_id,host_id,locale,visibility,sticky,published_at,content_id);
