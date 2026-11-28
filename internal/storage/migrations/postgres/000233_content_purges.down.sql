DO $$
BEGIN
  LOCK TABLE content_purges IN ACCESS EXCLUSIVE MODE;
  IF EXISTS (SELECT 1 FROM content_purges) THEN
    RAISE EXCEPTION 'retained purge records require a verified pre-update backup';
  END IF;
  DROP TABLE content_purges;
END $$;
