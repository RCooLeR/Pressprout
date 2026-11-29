DO $$
BEGIN
  LOCK TABLE content_type_archive_redirects IN ACCESS EXCLUSIVE MODE;
  IF EXISTS (SELECT 1 FROM content_type_archive_redirects) THEN
    RAISE EXCEPTION 'retained content type archive redirects require a verified pre-update backup';
  END IF;
  DROP TABLE content_type_archive_redirects;
END $$;
