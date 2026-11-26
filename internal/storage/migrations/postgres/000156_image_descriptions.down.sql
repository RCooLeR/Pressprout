DO $$
BEGIN
  LOCK TABLE image_descriptions IN ACCESS EXCLUSIVE MODE;
  IF EXISTS (SELECT 1 FROM image_descriptions) THEN
    RAISE EXCEPTION 'retained image descriptions require a verified pre-update backup';
  END IF;
  DROP TABLE image_descriptions;
END $$;
