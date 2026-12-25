ALTER TABLE site_users
    ADD COLUMN role character varying(16) COLLATE pg_catalog."C",
    ADD COLUMN custom_role character varying(48) COLLATE pg_catalog."C",
    ADD COLUMN locale character varying(64) DEFAULT ''::character varying NOT NULL COLLATE pg_catalog."C";
CREATE INDEX site_users_custom_role_idx ON site_users USING btree (site_id, custom_role);
