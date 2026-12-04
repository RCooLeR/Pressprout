CREATE TABLE consent_policies (
 site_id UUID NOT NULL,
 epoch VARCHAR(64) NOT NULL,
 policy_version BIGINT NOT NULL CHECK(policy_version>0),
 policy_json TEXT NOT NULL,
 created_at TIMESTAMPTZ NOT NULL,
 PRIMARY KEY(site_id,epoch,policy_version)
);