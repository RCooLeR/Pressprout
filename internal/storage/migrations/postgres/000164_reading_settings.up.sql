CREATE TABLE reading_settings (
site_id UUID NOT NULL,
host_id UUID NOT NULL,
version BIGINT NOT NULL CHECK (version>0),
default_locale VARCHAR(35) COLLATE "C" NOT NULL,
locales JSONB NOT NULL CHECK (jsonb_typeof(locales)='array' AND jsonb_array_length(locales) BETWEEN 1 AND 32),
PRIMARY KEY (site_id,host_id)
);
