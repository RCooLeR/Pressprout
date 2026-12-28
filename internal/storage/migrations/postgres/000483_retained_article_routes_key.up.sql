-- The same key as on MySQL, where 9.7 needs it.
ALTER TABLE retained_article_routes
    DROP CONSTRAINT retained_article_routes_pkey,
    ADD PRIMARY KEY (site_id, content_id, host_id, normalized_path);
