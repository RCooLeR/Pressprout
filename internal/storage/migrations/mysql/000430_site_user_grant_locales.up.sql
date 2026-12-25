CREATE TABLE site_user_grant_locales (
    site_id BINARY(16) NOT NULL,
    user_id BINARY(16) NOT NULL,
    ordinal SMALLINT NOT NULL,
    locale VARBINARY(64) NOT NULL,
    PRIMARY KEY (site_id, user_id, ordinal, locale),
    CONSTRAINT site_user_grant_locales_grant_fk FOREIGN KEY (site_id, user_id, ordinal) REFERENCES site_user_grants (site_id, user_id, ordinal) ON DELETE CASCADE,
    CONSTRAINT site_user_grant_locales_nonempty CHECK (locale <> '')
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;
