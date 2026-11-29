CREATE TABLE content_type_archive_redirects (
site_id UUID NOT NULL,
slug VARCHAR(200) COLLATE "C" NOT NULL,
type_id UUID NOT NULL,
PRIMARY KEY (site_id,slug),
FOREIGN KEY (type_id,site_id) REFERENCES content_types(type_id,site_id) ON DELETE CASCADE
);
