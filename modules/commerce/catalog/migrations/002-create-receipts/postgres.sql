CREATE TABLE IF NOT EXISTS {{prefix}}product_receipts (
  site_id UUID NOT NULL,
  request_id UUID NOT NULL,
  record_id UUID NOT NULL,
  actor_id UUID NOT NULL,
  fingerprint VARCHAR(64) COLLATE "C" NOT NULL,
  receipt TEXT NOT NULL,
  PRIMARY KEY (site_id,request_id)
);
