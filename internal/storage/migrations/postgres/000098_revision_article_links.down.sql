DO $$
BEGIN
  IF EXISTS (SELECT 1 FROM schema_versions WHERE definition @> '[{"reference_list":true}]'::jsonb) THEN
    RAISE EXCEPTION 'retained ordered article fields require a verified pre-update backup';
  END IF;
  ALTER TABLE article_revisions DROP COLUMN has_public_article_links;
END $$;
