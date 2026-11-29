ALTER TABLE security_ip_rules ADD COLUMN expires_at TIMESTAMPTZ;
CREATE INDEX security_ip_rules_expiry ON security_ip_rules(site_id,expires_at);
