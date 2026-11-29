CREATE TABLE site_seo_noindex_types (
    site_id BINARY(16) NOT NULL,
    type_key VARBINARY(64) NOT NULL,
    PRIMARY KEY (site_id, type_key),
    CONSTRAINT site_seo_noindex_types_settings FOREIGN KEY (site_id) REFERENCES site_seo_settings(site_id) ON DELETE CASCADE
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;
