CREATE TABLE federated_attempts (
  site_id BINARY(16) NOT NULL,
  attempt_digest BINARY(32) NOT NULL,
  expires_at DATETIME(6) NOT NULL,
  PRIMARY KEY (site_id,attempt_digest),
  INDEX federated_attempt_expiry (site_id,expires_at)
) ENGINE=InnoDB;
