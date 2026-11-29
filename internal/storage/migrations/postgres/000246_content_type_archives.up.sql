CREATE TABLE content_type_archives (
site_id UUID NOT NULL,
type_id UUID NOT NULL,
enabled BOOLEAN NOT NULL,
slug VARCHAR(200) COLLATE "C",
PRIMARY KEY (site_id,type_id),
UNIQUE (site_id,slug),
CHECK (enabled OR slug IS NULL),
FOREIGN KEY (type_id,site_id) REFERENCES content_types(type_id,site_id) ON DELETE CASCADE
);
