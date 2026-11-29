CREATE TABLE site_seo_noindex_types (
    site_id UUID NOT NULL REFERENCES site_seo_settings(site_id) ON DELETE CASCADE,
    type_key VARCHAR(64) COLLATE "C" NOT NULL,
    PRIMARY KEY (site_id, type_key)
);
