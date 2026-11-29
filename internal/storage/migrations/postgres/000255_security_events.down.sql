DO $$
BEGIN
  LOCK TABLE security_events IN ACCESS EXCLUSIVE MODE;
  IF EXISTS (SELECT 1 FROM security_events) THEN
    RAISE EXCEPTION 'retained security events require a verified pre-update backup';
  END IF;
  DROP TABLE security_events;
END $$;
