DO $$
BEGIN
  LOCK TABLE security_ip_rules IN ACCESS EXCLUSIVE MODE;
  IF EXISTS (SELECT 1 FROM security_ip_rules WHERE expires_at IS NOT NULL) THEN
    RAISE EXCEPTION 'temporary IP blocks would become permanent: remove them or let them expire first';
  END IF;
  DROP INDEX security_ip_rules_expiry;
  ALTER TABLE security_ip_rules DROP COLUMN expires_at;
END $$;
