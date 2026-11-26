CREATE TABLE federated_attempts (
  site_id UUID NOT NULL,
  attempt_digest BYTEA NOT NULL CHECK (OCTET_LENGTH(attempt_digest)=32),
  expires_at TIMESTAMPTZ NOT NULL,
  PRIMARY KEY (site_id,attempt_digest)
);
CREATE INDEX federated_attempt_expiry ON federated_attempts(site_id,expires_at);
