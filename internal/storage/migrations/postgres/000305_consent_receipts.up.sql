CREATE TABLE consent_receipts (
 site_id UUID NOT NULL,
 event_id VARCHAR(128) NOT NULL,
 receipt_id VARCHAR(128) NOT NULL,
 epoch VARCHAR(64) NOT NULL,
 policy_version BIGINT NOT NULL,
 receipt_json TEXT NOT NULL,
 received_at TIMESTAMPTZ NOT NULL,
 expires_at TIMESTAMPTZ NOT NULL,
 PRIMARY KEY(site_id,epoch,event_id),
 UNIQUE(site_id,receipt_id),
 FOREIGN KEY(site_id,epoch,policy_version) REFERENCES consent_policies(site_id,epoch,policy_version),
 CHECK(expires_at>received_at)
);