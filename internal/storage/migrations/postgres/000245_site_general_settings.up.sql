CREATE TABLE site_general_settings (
site_id UUID PRIMARY KEY,
version BIGINT NOT NULL CHECK (version > 0),
time_zone VARCHAR(64) COLLATE "C" NOT NULL,
date_format VARCHAR(64) NOT NULL,
time_format VARCHAR(64) NOT NULL,
week_start SMALLINT NOT NULL CHECK (week_start BETWEEN 0 AND 6),
admin_email VARCHAR(254) COLLATE "C" NOT NULL
);
