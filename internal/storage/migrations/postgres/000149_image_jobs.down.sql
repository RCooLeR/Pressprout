DO $$
BEGIN
  LOCK TABLE image_jobs IN ACCESS EXCLUSIVE MODE;
  IF EXISTS (SELECT 1 FROM image_jobs) THEN
    RAISE EXCEPTION 'retained image jobs require a verified pre-update backup';
  END IF;
  DROP TABLE image_jobs;
END $$;
