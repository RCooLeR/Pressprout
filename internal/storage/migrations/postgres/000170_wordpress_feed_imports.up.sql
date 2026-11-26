CREATE TABLE wordpress_feed_imports (
site_id UUID NOT NULL,
host_id UUID NOT NULL,
type_id UUID NOT NULL,
source_key VARCHAR(128) COLLATE "C" NOT NULL,
atom_feed_id TEXT COLLATE "C" NOT NULL CHECK (octet_length(atom_feed_id) BETWEEN 1 AND 2048),
PRIMARY KEY (site_id,host_id),
FOREIGN KEY (type_id,site_id) REFERENCES content_types(type_id,site_id)
);
