DO $$
BEGIN
  LOCK TABLE mail_routes IN ACCESS EXCLUSIVE MODE;
  IF EXISTS (SELECT 1 FROM mail_routes) THEN
    RAISE EXCEPTION 'retained mail routes require a verified pre-update backup';
  END IF;
  DROP TABLE mail_routes;
END $$;
