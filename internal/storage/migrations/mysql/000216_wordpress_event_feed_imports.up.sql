CREATE TABLE wordpress_event_feed_imports (
    site_id BINARY(16) NOT NULL,
    host_id BINARY(16) NOT NULL,
    type_id BINARY(16) NOT NULL,
    source_key VARBINARY(128) NOT NULL,
    atom_feed_id VARBINARY(2048) NOT NULL,
    field_map JSON NOT NULL,
    PRIMARY KEY (site_id,host_id),
    FOREIGN KEY (type_id,site_id) REFERENCES content_types(type_id,site_id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;
