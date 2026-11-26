CREATE TABLE taxonomy_field_groups (
    site_id BINARY(16) NOT NULL,
    kind VARBINARY(16) NOT NULL CHECK (kind IN ('category','tag')),
    group_key VARBINARY(64) NOT NULL,
    title VARCHAR(160) NOT NULL,
    version BIGINT NOT NULL CHECK (version>0),
    definition JSON NOT NULL,
    PRIMARY KEY (site_id,kind,group_key)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;
