DO $$
BEGIN
  LOCK TABLE content_quality_findings IN ACCESS EXCLUSIVE MODE;
  IF EXISTS (SELECT 1 FROM content_quality_findings) THEN
    RAISE EXCEPTION 'retained content quality findings require a verified pre-update backup';
  END IF;
  DROP TABLE content_quality_findings;
END $$;
