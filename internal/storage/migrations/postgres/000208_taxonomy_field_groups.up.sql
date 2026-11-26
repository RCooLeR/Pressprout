CREATE TABLE taxonomy_field_groups (
    site_id UUID NOT NULL,
    kind VARCHAR(16) COLLATE "C" NOT NULL CHECK (kind IN ('category','tag')),
    group_key VARCHAR(64) COLLATE "C" NOT NULL,
    title VARCHAR(160) NOT NULL,
    version BIGINT NOT NULL CHECK (version>0),
    definition JSONB NOT NULL,
    PRIMARY KEY (site_id,kind,group_key)
);
