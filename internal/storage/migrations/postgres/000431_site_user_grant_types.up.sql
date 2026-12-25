CREATE TABLE site_user_grant_types (
    site_id uuid NOT NULL,
    user_id uuid NOT NULL,
    ordinal smallint NOT NULL,
    type_id uuid NOT NULL,
    PRIMARY KEY (site_id, user_id, ordinal, type_id),
    FOREIGN KEY (site_id, user_id, ordinal) REFERENCES site_user_grants(site_id, user_id, ordinal) ON DELETE CASCADE,
    FOREIGN KEY (type_id, site_id) REFERENCES content_types(type_id, site_id)
);
CREATE INDEX site_user_grant_types_type_idx ON site_user_grant_types USING btree (site_id, type_id);
