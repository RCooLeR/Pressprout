CREATE TABLE IF NOT EXISTS {{prefix}}products (
  site_id UUID NOT NULL,
  record_id UUID NOT NULL,
  version BIGINT NOT NULL,
  last_request_id UUID NOT NULL,
  private_data TEXT,
  public_data TEXT,
  purged BOOLEAN NOT NULL,
  PRIMARY KEY (site_id,record_id),
  CONSTRAINT {{prefix}}product_version_ck CHECK (version > 0)
);
