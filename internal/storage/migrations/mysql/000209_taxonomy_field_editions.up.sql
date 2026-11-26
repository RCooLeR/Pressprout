CREATE TABLE taxonomy_field_editions (
    site_id BINARY(16) NOT NULL,
    kind VARBINARY(16) NOT NULL CHECK (kind IN ('category','tag')),
    group_key VARBINARY(64) NOT NULL,
    term_id BINARY(16) NOT NULL,
    locale VARBINARY(35) NOT NULL,
    version BIGINT NOT NULL CHECK (version>0),
    fields JSON NOT NULL,
    PRIMARY KEY (site_id,kind,group_key,term_id,locale),
    FOREIGN KEY (site_id,kind,group_key) REFERENCES taxonomy_field_groups(site_id,kind,group_key),
    FOREIGN KEY (site_id,locale,term_id) REFERENCES taxonomy_localizations(site_id,locale,term_id),
    FOREIGN KEY (site_id,term_id,kind) REFERENCES taxonomy_terms(site_id,term_id,kind)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;
