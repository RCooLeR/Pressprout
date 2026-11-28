CREATE TABLE site_account_audit (
site_id UUID NOT NULL,
audit_id UUID NOT NULL,
actor_id UUID,
action VARCHAR(64) COLLATE "C" NOT NULL CHECK (action<>''),
user_id UUID,
role_id VARCHAR(48) COLLATE "C",
details JSONB NOT NULL CHECK (jsonb_typeof(details)='object' AND octet_length(details::text)<=4096),
created_at TIMESTAMPTZ NOT NULL,
PRIMARY KEY (site_id,audit_id),
FOREIGN KEY (site_id,actor_id) REFERENCES site_users(site_id,user_id),
FOREIGN KEY (site_id,user_id) REFERENCES site_users(site_id,user_id)
);
CREATE INDEX site_account_audit_user ON site_account_audit(site_id,user_id,audit_id);
CREATE INDEX site_account_audit_role ON site_account_audit(site_id,role_id,audit_id);
