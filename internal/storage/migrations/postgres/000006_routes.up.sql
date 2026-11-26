CREATE TABLE routes (
site_id UUID NOT NULL,
host_id UUID NOT NULL,
normalized_path VARCHAR(512) COLLATE "C" CHECK (octet_length(normalized_path) <= 512) NOT NULL,
content_id UUID NOT NULL,
kind VARCHAR(16) NOT NULL CHECK (kind IN ('canonical','redirect')),
PRIMARY KEY (site_id, host_id, normalized_path),
FOREIGN KEY (content_id, site_id) REFERENCES content_items(content_id, site_id)
);

