-- MySQL 9.7 looks up the parent row through the index that starts with the foreign key's columns,
-- and refuses the row when that index also holds a long address. The primary key therefore starts
-- with site_id, and the foreign key gets an index of its own.
ALTER TABLE retained_article_routes
    DROP PRIMARY KEY,
    ADD PRIMARY KEY (site_id, content_id, host_id, normalized_path),
    ADD KEY retained_article_routes_content_idx (content_id, site_id);
