CREATE TABLE taxonomy_field_editions (
    site_id UUID NOT NULL,
    kind VARCHAR(16) COLLATE "C" NOT NULL CHECK (kind IN ('category','tag')),
    group_key VARCHAR(64) COLLATE "C" NOT NULL,
    term_id UUID NOT NULL,
    locale VARCHAR(35) COLLATE "C" NOT NULL,
    version BIGINT NOT NULL CHECK (version>0),
    fields JSONB NOT NULL,
    PRIMARY KEY (site_id,kind,group_key,term_id,locale),
    FOREIGN KEY (site_id,kind,group_key) REFERENCES taxonomy_field_groups(site_id,kind,group_key),
    FOREIGN KEY (site_id,locale,term_id) REFERENCES taxonomy_localizations(site_id,locale,term_id),
    FOREIGN KEY (site_id,term_id,kind) REFERENCES taxonomy_terms(site_id,term_id,kind)
);
