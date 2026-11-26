CREATE TABLE wordpress_event_feed_identities (
    site_id BINARY(16) NOT NULL,
    host_id BINARY(16) NOT NULL,
    content_id BINARY(16) NOT NULL,
    rss_guid VARBINARY(2048) NOT NULL,
    rss_permalink BOOLEAN NOT NULL CHECK (rss_permalink IN (TRUE,FALSE)),
    atom_id VARBINARY(2048) NOT NULL,
    PRIMARY KEY (content_id,site_id,host_id),
    UNIQUE (site_id,host_id,rss_guid),
    UNIQUE (site_id,host_id,atom_id),
    FOREIGN KEY (site_id,host_id) REFERENCES wordpress_event_feed_imports(site_id,host_id),
    FOREIGN KEY (content_id,site_id) REFERENCES content_items(content_id,site_id),
    FOREIGN KEY (content_id) REFERENCES wordpress_import_items(content_id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;
