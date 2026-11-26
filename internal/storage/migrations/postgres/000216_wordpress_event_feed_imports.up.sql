CREATE TABLE wordpress_event_feed_imports (
    site_id UUID NOT NULL,
    host_id UUID NOT NULL,
    type_id UUID NOT NULL,
    source_key VARCHAR(128) COLLATE "C" NOT NULL,
    atom_feed_id TEXT COLLATE "C" NOT NULL,
    field_map JSONB NOT NULL,
    PRIMARY KEY (site_id,host_id),
    FOREIGN KEY (type_id,site_id) REFERENCES content_types(type_id,site_id)
);
