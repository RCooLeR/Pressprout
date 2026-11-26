DO $$
BEGIN
  IF EXISTS (SELECT 1 FROM article_revisions WHERE module_overrides IS NOT NULL) THEN
    RAISE EXCEPTION 'retained module overrides require a verified pre-update backup';
  END IF;
  ALTER TABLE article_revisions DROP COLUMN module_overrides;
END $$;
