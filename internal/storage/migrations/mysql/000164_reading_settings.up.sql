CREATE TABLE reading_settings (
site_id BINARY(16) NOT NULL,
host_id BINARY(16) NOT NULL,
version BIGINT NOT NULL CHECK (version>0),
default_locale VARCHAR(35) NOT NULL,
locales JSON NOT NULL CHECK (JSON_TYPE(locales)='ARRAY' AND JSON_LENGTH(locales) BETWEEN 1 AND 32),
PRIMARY KEY (site_id,host_id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;
