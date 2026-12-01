CREATE TABLE IF NOT EXISTS {{prefix}}product_receipts (
  site_id BINARY(16) NOT NULL,
  request_id BINARY(16) NOT NULL,
  record_id BINARY(16) NOT NULL,
  actor_id BINARY(16) NOT NULL,
  fingerprint VARCHAR(64) COLLATE utf8mb4_bin NOT NULL,
  receipt MEDIUMTEXT NOT NULL,
  PRIMARY KEY (site_id,request_id)
) ENGINE=InnoDB DEFAULT CHARACTER SET utf8mb4 COLLATE utf8mb4_bin;
