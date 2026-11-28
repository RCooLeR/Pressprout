DO $$
BEGIN
  LOCK TABLE content_type_settings IN ACCESS EXCLUSIVE MODE;
  IF EXISTS (SELECT 1 FROM content_type_settings) THEN
    RAISE EXCEPTION 'retained content type settings require a verified pre-update backup';
  END IF;
  DROP TABLE content_type_settings;
END $$;
