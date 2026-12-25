CREATE TABLE site_user_grant_gardens (
    site_id uuid NOT NULL,
    user_id uuid NOT NULL,
    ordinal smallint NOT NULL,
    garden_id uuid NOT NULL,
    PRIMARY KEY (site_id, user_id, ordinal, garden_id),
    FOREIGN KEY (site_id, user_id, ordinal) REFERENCES site_user_grants(site_id, user_id, ordinal) ON DELETE CASCADE,
    FOREIGN KEY (site_id, garden_id) REFERENCES gardens(site_id, garden_id)
);
CREATE INDEX site_user_grant_gardens_garden_idx ON site_user_grant_gardens USING btree (site_id, garden_id);
