ALTER TABLE retained_article_routes
    DROP CONSTRAINT retained_article_routes_pkey,
    ADD PRIMARY KEY (content_id, site_id, host_id, normalized_path);
