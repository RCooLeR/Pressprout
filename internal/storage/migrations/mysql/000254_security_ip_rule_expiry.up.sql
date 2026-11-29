ALTER TABLE security_ip_rules ADD COLUMN expires_at DATETIME(6),
ADD KEY security_ip_rules_expiry (site_id,expires_at);
