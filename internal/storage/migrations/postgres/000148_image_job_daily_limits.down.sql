DO $$
BEGIN
  LOCK TABLE image_job_daily_limits IN ACCESS EXCLUSIVE MODE;
  IF EXISTS (SELECT 1 FROM image_job_daily_limits) THEN
    RAISE EXCEPTION 'retained image job budgets require a verified pre-update backup';
  END IF;
  DROP TABLE image_job_daily_limits;
END $$;
