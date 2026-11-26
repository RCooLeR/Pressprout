CREATE TABLE site_seo_settings (
site_id UUID PRIMARY KEY,
version BIGINT NOT NULL CHECK (version > 0),
definition JSONB NOT NULL
);
