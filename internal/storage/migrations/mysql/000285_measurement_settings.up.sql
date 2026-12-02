CREATE TABLE measurement_settings (
    site_id BINARY(16) PRIMARY KEY,
    enabled BOOLEAN NOT NULL,
    measurement_id VARCHAR(34) NOT NULL,
    settings_version BIGINT NOT NULL CHECK (settings_version > 0 AND settings_version <= 9007199254740991),
    CHECK (NOT enabled OR measurement_id <> '')
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;
