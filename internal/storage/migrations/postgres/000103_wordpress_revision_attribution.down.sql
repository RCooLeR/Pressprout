DO $$
BEGIN
  IF EXISTS (SELECT 1 FROM wordpress_revision_attribution) THEN
    RAISE EXCEPTION 'retained WordPress revision attribution requires a verified pre-update backup';
  END IF;
  DROP TABLE wordpress_revision_attribution;
END $$;
