CREATE TABLE module_projections (
site_id UUID NOT NULL,
consumer VARCHAR(64) COLLATE "C" NOT NULL,
content_id UUID NOT NULL,
projection_version BIGINT NOT NULL CHECK (projection_version > 0),
publication_generation BIGINT NOT NULL CHECK (publication_generation > 0),
revision BIGINT NOT NULL CHECK (revision >= 0),
projection_data TEXT NOT NULL,
PRIMARY KEY (site_id,consumer,content_id,projection_version),
FOREIGN KEY (content_id,site_id) REFERENCES content_items(content_id,site_id)
);
