CREATE TABLE consent_policies (
 site_id BINARY(16) NOT NULL,
 epoch VARCHAR(64) NOT NULL,
 policy_version BIGINT NOT NULL CHECK(policy_version>0),
 policy_json LONGTEXT NOT NULL,
 created_at DATETIME(6) NOT NULL,
 PRIMARY KEY(site_id,epoch,policy_version)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;