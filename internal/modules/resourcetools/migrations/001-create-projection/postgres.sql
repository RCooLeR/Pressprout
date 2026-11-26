CREATE TABLE IF NOT EXISTS {{prefix}}projections (
  site_id UUID NOT NULL,
  consumer VARCHAR(64) COLLATE "C" NOT NULL,
  content_id UUID NOT NULL,
  projection_version BIGINT NOT NULL,
  publication_generation BIGINT NOT NULL,
  revision BIGINT NOT NULL,
  projection_data TEXT NOT NULL,
  PRIMARY KEY (site_id,consumer,content_id,projection_version),
  CONSTRAINT {{prefix}}projection_content_fk FOREIGN KEY (content_id,site_id) REFERENCES content_items(content_id,site_id),
  CONSTRAINT {{prefix}}projection_version_ck CHECK (projection_version > 0),
  CONSTRAINT {{prefix}}projection_generation_ck CHECK (publication_generation > 0),
  CONSTRAINT {{prefix}}projection_revision_ck CHECK (revision >= 0)
);
