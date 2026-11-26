CREATE INDEX CONCURRENTLY published_host_type_archive_idx ON published_items(site_id,host_id,locale,visibility,type_id,published_at,content_id);
