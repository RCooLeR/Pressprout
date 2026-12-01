SET LOCAL lock_timeout = '5s';
SET LOCAL statement_timeout = '120s';
CREATE TABLE search_settings (
site_id UUID NOT NULL,
host_id UUID NOT NULL,
version BIGINT NOT NULL CHECK (version > 0),
mode VARCHAR(16) COLLATE "C" NOT NULL CHECK (mode IN ('runtime','keyword','hybrid')),
profile_id VARCHAR(64) COLLATE "C" NOT NULL,
PRIMARY KEY(site_id,host_id),
CHECK ((mode='hybrid' AND profile_id ~ '^[a-f0-9]{64}$') OR (mode IN ('runtime','keyword') AND profile_id=''))
);
