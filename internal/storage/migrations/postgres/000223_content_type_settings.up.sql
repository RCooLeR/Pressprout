CREATE TABLE content_type_settings (
site_id UUID NOT NULL,
type_id UUID NOT NULL,
version BIGINT NOT NULL CHECK (version>0),
settings JSONB NOT NULL,
PRIMARY KEY (site_id,type_id),
FOREIGN KEY (type_id,site_id) REFERENCES content_types(type_id,site_id) ON DELETE CASCADE
);
