CREATE TABLE user_field_groups (
    site_id UUID NOT NULL,
    group_key VARCHAR(64) COLLATE "C" NOT NULL,
    title VARCHAR(160) NOT NULL,
    version BIGINT NOT NULL CHECK (version>0),
    definition JSONB NOT NULL,
    PRIMARY KEY (site_id,group_key)
);
