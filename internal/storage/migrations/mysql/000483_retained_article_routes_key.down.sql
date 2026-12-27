ALTER TABLE retained_article_routes
    DROP PRIMARY KEY,
    DROP KEY retained_article_routes_content_idx,
    ADD PRIMARY KEY (content_id, site_id, host_id, normalized_path);
