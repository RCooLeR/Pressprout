CREATE TABLE site_user_grant_gardens (
    site_id BINARY(16) NOT NULL,
    user_id BINARY(16) NOT NULL,
    ordinal SMALLINT NOT NULL,
    garden_id BINARY(16) NOT NULL,
    PRIMARY KEY (site_id, user_id, ordinal, garden_id),
    KEY site_user_grant_gardens_garden_idx (site_id, garden_id),
    CONSTRAINT site_user_grant_gardens_grant_fk FOREIGN KEY (site_id, user_id, ordinal) REFERENCES site_user_grants (site_id, user_id, ordinal) ON DELETE CASCADE,
    CONSTRAINT site_user_grant_gardens_garden_fk FOREIGN KEY (site_id, garden_id) REFERENCES gardens (site_id, garden_id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;
