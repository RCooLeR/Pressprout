DO $$
BEGIN
  LOCK TABLE wordpress_import_items, article_revisions IN ACCESS EXCLUSIVE MODE;
  IF EXISTS (SELECT 1 FROM wordpress_import_items WHERE convert_lists)
    OR EXISTS (SELECT 1 FROM article_revisions
      WHERE CASE WHEN body IS JSON OBJECT THEN
        body::json->>'format' = 'pressprout.blocks' AND body::json->'list_blocks' IS NOT NULL
      ELSE FALSE END)
  THEN
    RAISE EXCEPTION 'retained native lists require a verified pre-update backup';
  END IF;
  ALTER TABLE wordpress_import_items DROP COLUMN list_revision, DROP COLUMN convert_lists;
END $$;
