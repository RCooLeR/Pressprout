CREATE TABLE measurement_settings (
    site_id UUID PRIMARY KEY,
    enabled BOOLEAN NOT NULL,
    measurement_id VARCHAR(34) NOT NULL,
    settings_version BIGINT NOT NULL CHECK (settings_version > 0 AND settings_version <= 9007199254740991),
    CHECK (NOT enabled OR measurement_id <> '')
);
