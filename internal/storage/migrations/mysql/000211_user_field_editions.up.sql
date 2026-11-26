CREATE TABLE user_field_editions (
    site_id BINARY(16) NOT NULL,
    user_id BINARY(16) NOT NULL,
    group_key VARBINARY(64) NOT NULL,
    version BIGINT NOT NULL CHECK (version>0),
    fields JSON NOT NULL,
    PRIMARY KEY (site_id,user_id,group_key),
    KEY user_field_editions_group_idx (site_id,group_key,user_id),
    FOREIGN KEY (site_id,user_id) REFERENCES site_users(site_id,user_id),
    FOREIGN KEY (site_id,group_key) REFERENCES user_field_groups(site_id,group_key)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;
