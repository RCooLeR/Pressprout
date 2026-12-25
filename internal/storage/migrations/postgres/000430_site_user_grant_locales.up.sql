CREATE TABLE site_user_grant_locales (
    site_id uuid NOT NULL,
    user_id uuid NOT NULL,
    ordinal smallint NOT NULL,
    locale character varying(64) NOT NULL COLLATE pg_catalog."C",
    PRIMARY KEY (site_id, user_id, ordinal, locale),
    FOREIGN KEY (site_id, user_id, ordinal) REFERENCES site_user_grants(site_id, user_id, ordinal) ON DELETE CASCADE,
    CONSTRAINT site_user_grant_locales_nonempty CHECK (locale <> '')
);
