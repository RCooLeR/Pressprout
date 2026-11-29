CREATE TABLE site_general_settings (
site_id BINARY(16) PRIMARY KEY,
version BIGINT NOT NULL CHECK (version > 0),
time_zone VARCHAR(64) NOT NULL,
date_format VARCHAR(64) NOT NULL,
time_format VARCHAR(64) NOT NULL,
week_start SMALLINT NOT NULL CHECK (week_start BETWEEN 0 AND 6),
admin_email VARCHAR(254) NOT NULL
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;
