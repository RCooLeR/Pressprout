CREATE TABLE wordpress_event_feed_identities (
    site_id UUID NOT NULL,
    host_id UUID NOT NULL,
    content_id UUID NOT NULL,
    rss_guid TEXT COLLATE "C" NOT NULL,
    rss_permalink BOOLEAN NOT NULL CHECK (rss_permalink IN (TRUE,FALSE)),
    atom_id TEXT COLLATE "C" NOT NULL,
    PRIMARY KEY (content_id,site_id,host_id),
    UNIQUE (site_id,host_id,rss_guid),
    UNIQUE (site_id,host_id,atom_id),
    FOREIGN KEY (site_id,host_id) REFERENCES wordpress_event_feed_imports(site_id,host_id),
    FOREIGN KEY (content_id,site_id) REFERENCES content_items(content_id,site_id),
    FOREIGN KEY (content_id) REFERENCES wordpress_import_items(content_id)
);
