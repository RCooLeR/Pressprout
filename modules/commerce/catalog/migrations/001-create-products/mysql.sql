CREATE TABLE IF NOT EXISTS {{prefix}}products (
  site_id BINARY(16) NOT NULL,
  record_id BINARY(16) NOT NULL,
  version BIGINT NOT NULL,
  last_request_id BINARY(16) NOT NULL,
  private_data MEDIUMTEXT,
  public_data MEDIUMTEXT,
  purged BOOLEAN NOT NULL,
  PRIMARY KEY (site_id,record_id),
  CONSTRAINT {{prefix}}product_version_ck CHECK (version > 0)
) ENGINE=InnoDB DEFAULT CHARACTER SET utf8mb4 COLLATE utf8mb4_bin;
