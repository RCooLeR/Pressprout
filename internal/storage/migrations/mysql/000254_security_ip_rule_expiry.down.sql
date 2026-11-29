-- require_no_temporary_ip_rules
ALTER TABLE security_ip_rules DROP KEY security_ip_rules_expiry, DROP COLUMN expires_at;
