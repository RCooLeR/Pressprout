CREATE TABLE IF NOT EXISTS {{prefix}}projections (
  site_id BINARY(16) NOT NULL,
  consumer VARCHAR(64) COLLATE utf8mb4_bin NOT NULL,
  content_id BINARY(16) NOT NULL,
  projection_version BIGINT NOT NULL,
  publication_generation BIGINT NOT NULL,
  revision BIGINT NOT NULL,
  projection_data MEDIUMTEXT NOT NULL,
  PRIMARY KEY (site_id,consumer,content_id,projection_version),
  CONSTRAINT {{prefix}}projection_content_fk FOREIGN KEY (content_id,site_id) REFERENCES content_items(content_id,site_id),
  CONSTRAINT {{prefix}}projection_version_ck CHECK (projection_version > 0),
  CONSTRAINT {{prefix}}projection_generation_ck CHECK (publication_generation > 0),
  CONSTRAINT {{prefix}}projection_revision_ck CHECK (revision >= 0)
) ENGINE=InnoDB DEFAULT CHARACTER SET utf8mb4 COLLATE utf8mb4_bin;
