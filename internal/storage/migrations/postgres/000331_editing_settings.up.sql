CREATE TABLE editing_settings (
 site_id UUID PRIMARY KEY,
 exclusive_editing BOOLEAN NOT NULL,
 version BIGINT NOT NULL CHECK(version>0)
);
