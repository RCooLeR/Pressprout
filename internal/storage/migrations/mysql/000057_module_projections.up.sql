CREATE TABLE module_projections (
site_id BINARY(16) NOT NULL,
consumer VARCHAR(64) COLLATE utf8mb4_bin NOT NULL,
content_id BINARY(16) NOT NULL,
projection_version BIGINT NOT NULL CHECK (projection_version > 0),
publication_generation BIGINT NOT NULL CHECK (publication_generation > 0),
revision BIGINT NOT NULL CHECK (revision >= 0),
projection_data MEDIUMTEXT NOT NULL,
PRIMARY KEY (site_id,consumer,content_id,projection_version),
FOREIGN KEY (content_id,site_id) REFERENCES content_items(content_id,site_id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;
