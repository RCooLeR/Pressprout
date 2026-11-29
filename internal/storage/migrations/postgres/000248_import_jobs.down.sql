DO $$
BEGIN
  LOCK TABLE import_jobs IN ACCESS EXCLUSIVE MODE;
  IF EXISTS (SELECT 1 FROM import_jobs) THEN
    RAISE EXCEPTION 'retained import jobs require a verified pre-update backup';
  END IF;
  DROP TABLE import_jobs;
END $$;
