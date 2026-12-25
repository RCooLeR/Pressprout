CREATE TABLE site_user_grants (
    site_id BINARY(16) NOT NULL,
    user_id BINARY(16) NOT NULL,
    ordinal SMALLINT NOT NULL,
    role VARCHAR(16) DEFAULT NULL,
    custom_role VARBINARY(48) DEFAULT NULL,
    all_gardens TINYINT(1) NOT NULL,
    all_locales TINYINT(1) NOT NULL,
    all_types TINYINT(1) NOT NULL,
    ends_at DATETIME(6) DEFAULT NULL,
    PRIMARY KEY (site_id, user_id, ordinal),
    KEY site_user_grants_custom_role_idx (site_id, custom_role),
    CONSTRAINT site_user_grants_user_fk FOREIGN KEY (site_id, user_id) REFERENCES site_users (site_id, user_id) ON DELETE CASCADE,
    CONSTRAINT site_user_grants_custom_role_fk FOREIGN KEY (site_id, custom_role) REFERENCES site_roles (site_id, role_id),
    CONSTRAINT site_user_grants_ordinal_check CHECK (ordinal BETWEEN 0 AND 19),
    CONSTRAINT site_user_grants_role_xor CHECK ((role IS NULL) <> (custom_role IS NULL)),
    CONSTRAINT site_user_grants_builtin_roles CHECK (role IS NULL OR role IN ('admin', 'editor', 'translator', 'publisher'))
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;
