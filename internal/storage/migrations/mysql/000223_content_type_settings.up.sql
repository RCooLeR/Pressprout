CREATE TABLE content_type_settings (
site_id BINARY(16) NOT NULL,
type_id BINARY(16) NOT NULL,
version BIGINT NOT NULL CHECK (version>0),
settings JSON NOT NULL,
PRIMARY KEY (site_id,type_id),
FOREIGN KEY (type_id,site_id) REFERENCES content_types(type_id,site_id) ON DELETE CASCADE
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;
