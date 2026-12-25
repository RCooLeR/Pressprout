CREATE TABLE site_user_grants (
    site_id uuid NOT NULL,
    user_id uuid NOT NULL,
    ordinal smallint NOT NULL,
    role character varying(16) COLLATE pg_catalog."C",
    custom_role character varying(48) COLLATE pg_catalog."C",
    all_gardens boolean NOT NULL,
    all_locales boolean NOT NULL,
    all_types boolean NOT NULL,
    ends_at timestamp(6) with time zone,
    PRIMARY KEY (site_id, user_id, ordinal),
    FOREIGN KEY (site_id, user_id) REFERENCES site_users(site_id, user_id) ON DELETE CASCADE,
    FOREIGN KEY (site_id, custom_role) REFERENCES site_roles(site_id, role_id),
    CONSTRAINT site_user_grants_ordinal_check CHECK (ordinal BETWEEN 0 AND 19),
    CONSTRAINT site_user_grants_role_xor CHECK ((role IS NULL) <> (custom_role IS NULL)),
    CONSTRAINT site_user_grants_builtin_roles CHECK (role IS NULL OR role IN ('admin', 'editor', 'translator', 'publisher'))
);
CREATE INDEX site_user_grants_custom_role_idx ON site_user_grants USING btree (site_id, custom_role);
