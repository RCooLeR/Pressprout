DO $$
BEGIN
  LOCK TABLE site_seo_noindex_types IN ACCESS EXCLUSIVE MODE;
  IF EXISTS (SELECT 1 FROM site_seo_noindex_types) THEN
    RAISE EXCEPTION 'content types kept out of search require a verified pre-update backup';
  END IF;
  DROP TABLE site_seo_noindex_types;
END $$;
