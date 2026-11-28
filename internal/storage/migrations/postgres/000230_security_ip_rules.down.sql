DO $$
BEGIN
  LOCK TABLE security_ip_rules IN ACCESS EXCLUSIVE MODE;
  IF EXISTS (SELECT 1 FROM security_ip_rules) THEN
    RAISE EXCEPTION 'retained IP allow and block lists require a verified pre-update backup';
  END IF;
  DROP TABLE security_ip_rules;
END $$;
