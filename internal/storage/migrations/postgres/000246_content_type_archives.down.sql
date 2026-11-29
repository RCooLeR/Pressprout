DO $$
BEGIN
  LOCK TABLE content_type_archives IN ACCESS EXCLUSIVE MODE;
  IF EXISTS (SELECT 1 FROM content_type_archives) THEN
    RAISE EXCEPTION 'retained content type archive addresses require a verified pre-update backup';
  END IF;
  DROP TABLE content_type_archives;
END $$;
