CREATE TABLE wordpress_feed_identities (
site_id UUID NOT NULL,
host_id UUID NOT NULL,
content_id UUID NOT NULL,
rss_guid TEXT COLLATE "C" NOT NULL CHECK (octet_length(rss_guid) BETWEEN 1 AND 2048),
rss_permalink BOOLEAN NOT NULL,
atom_id TEXT COLLATE "C" NOT NULL CHECK (octet_length(atom_id) BETWEEN 1 AND 2048),
PRIMARY KEY (content_id,site_id,host_id),
UNIQUE (site_id,host_id,rss_guid),
UNIQUE (site_id,host_id,atom_id),
FOREIGN KEY (site_id,host_id) REFERENCES wordpress_feed_imports(site_id,host_id),
FOREIGN KEY (content_id,site_id) REFERENCES content_items(content_id,site_id),
FOREIGN KEY (content_id) REFERENCES wordpress_import_items(content_id)
);
