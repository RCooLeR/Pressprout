CREATE TABLE user_field_editions (
    site_id UUID NOT NULL,
    user_id UUID NOT NULL,
    group_key VARCHAR(64) COLLATE "C" NOT NULL,
    version BIGINT NOT NULL CHECK (version>0),
    fields JSONB NOT NULL,
    PRIMARY KEY (site_id,user_id,group_key),
    FOREIGN KEY (site_id,user_id) REFERENCES site_users(site_id,user_id),
    FOREIGN KEY (site_id,group_key) REFERENCES user_field_groups(site_id,group_key)
);
CREATE INDEX user_field_editions_group_idx ON user_field_editions(site_id,group_key,user_id);
