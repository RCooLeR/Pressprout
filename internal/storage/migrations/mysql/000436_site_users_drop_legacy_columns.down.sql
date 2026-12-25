ALTER TABLE site_users
    ADD COLUMN role VARCHAR(16) DEFAULT NULL,
    ADD COLUMN custom_role VARBINARY(48) DEFAULT NULL,
    ADD COLUMN locale VARBINARY(64) NOT NULL DEFAULT '',
    ADD INDEX site_users_custom_role_idx (site_id, custom_role);
