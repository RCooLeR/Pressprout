CREATE TABLE consent_receipts (
 site_id BINARY(16) NOT NULL,
 event_id VARCHAR(128) NOT NULL,
 receipt_id VARCHAR(128) NOT NULL,
 epoch VARCHAR(64) NOT NULL,
 policy_version BIGINT NOT NULL,
 receipt_json LONGTEXT NOT NULL,
 received_at DATETIME(6) NOT NULL,
 expires_at DATETIME(6) NOT NULL,
 PRIMARY KEY(site_id,epoch,event_id),
 UNIQUE(site_id,receipt_id),
 FOREIGN KEY(site_id,epoch,policy_version) REFERENCES consent_policies(site_id,epoch,policy_version),
 CHECK(expires_at>received_at)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;