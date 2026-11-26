UPDATE published_items p SET wordpress_feed_member=FALSE
WHERE p.wordpress_feed_member AND EXISTS (
    SELECT 1 FROM wordpress_import_items w WHERE w.content_id=p.content_id AND w.site_id=p.site_id
) AND NOT EXISTS (
    SELECT 1 FROM wordpress_feed_identities i WHERE i.content_id=p.content_id AND i.site_id=p.site_id AND i.host_id=p.host_id
);
