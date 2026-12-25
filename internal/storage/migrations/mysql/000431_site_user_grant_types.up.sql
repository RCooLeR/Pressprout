CREATE TABLE site_user_grant_types (
    site_id BINARY(16) NOT NULL,
    user_id BINARY(16) NOT NULL,
    ordinal SMALLINT NOT NULL,
    type_id BINARY(16) NOT NULL,
    PRIMARY KEY (site_id, user_id, ordinal, type_id),
    KEY site_user_grant_types_type_idx (type_id, site_id),
    CONSTRAINT site_user_grant_types_grant_fk FOREIGN KEY (site_id, user_id, ordinal) REFERENCES site_user_grants (site_id, user_id, ordinal) ON DELETE CASCADE,
    CONSTRAINT site_user_grant_types_type_fk FOREIGN KEY (type_id, site_id) REFERENCES content_types (type_id, site_id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;
