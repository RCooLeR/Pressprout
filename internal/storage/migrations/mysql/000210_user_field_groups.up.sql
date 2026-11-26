CREATE TABLE user_field_groups (
    site_id BINARY(16) NOT NULL,
    group_key VARBINARY(64) NOT NULL,
    title VARCHAR(160) NOT NULL,
    version BIGINT NOT NULL CHECK (version>0),
    definition JSON NOT NULL,
    PRIMARY KEY (site_id,group_key)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;
