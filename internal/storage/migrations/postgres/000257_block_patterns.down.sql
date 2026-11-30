DO $$
BEGIN
  LOCK TABLE block_patterns IN ACCESS EXCLUSIVE MODE;
  IF EXISTS (SELECT 1 FROM block_patterns) THEN
    RAISE EXCEPTION 'retained block patterns require a verified pre-update backup';
  END IF;
  DROP TABLE block_patterns;
END $$;
