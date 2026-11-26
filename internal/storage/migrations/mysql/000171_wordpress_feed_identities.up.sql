CREATE TABLE wordpress_feed_identities (
site_id BINARY(16) NOT NULL,
host_id BINARY(16) NOT NULL,
content_id BINARY(16) NOT NULL,
rss_guid VARBINARY(2048) NOT NULL CHECK (OCTET_LENGTH(rss_guid)>0),
rss_permalink BOOLEAN NOT NULL CHECK (rss_permalink IN (0,1)),
atom_id VARBINARY(2048) NOT NULL CHECK (OCTET_LENGTH(atom_id)>0),
PRIMARY KEY (content_id,site_id,host_id),
UNIQUE (site_id,host_id,rss_guid),
UNIQUE (site_id,host_id,atom_id),
FOREIGN KEY (site_id,host_id) REFERENCES wordpress_feed_imports(site_id,host_id),
FOREIGN KEY (content_id,site_id) REFERENCES content_items(content_id,site_id),
FOREIGN KEY (content_id) REFERENCES wordpress_import_items(content_id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;
