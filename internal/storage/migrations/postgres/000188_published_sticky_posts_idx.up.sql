CREATE INDEX CONCURRENTLY published_sticky_posts_idx ON published_items(site_id,host_id,locale,visibility,type_id,sticky,published_at,content_id);
