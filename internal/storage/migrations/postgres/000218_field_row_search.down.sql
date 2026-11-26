DO $$
BEGIN
  LOCK TABLE content_search_documents, schema_versions IN ACCESS EXCLUSIVE MODE;
  IF EXISTS (SELECT 1 FROM content_search_documents WHERE field_policy_version<>0)
     OR EXISTS (SELECT 1 FROM schema_versions WHERE definition::jsonb @> '[{"searchable":true}]'::jsonb) THEN
    RAISE EXCEPTION 'retained field-row search requires a verified pre-update backup';
  END IF;
  ALTER TABLE content_search_documents DROP COLUMN field_search_text, DROP COLUMN field_policy_version;
END $$;
