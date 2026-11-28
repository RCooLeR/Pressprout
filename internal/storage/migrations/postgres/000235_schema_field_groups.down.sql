DO $$
BEGIN
  LOCK TABLE schema_versions, site_option_pages, taxonomy_field_groups, user_field_groups IN ACCESS EXCLUSIVE MODE;
  IF EXISTS (SELECT 1 FROM schema_versions WHERE field_groups IS NOT NULL
      OR definition @? '$[*].instructions' OR definition @? '$[*].group')
    OR EXISTS (SELECT 1 FROM site_option_pages WHERE definition @? '$[*].instructions')
    OR EXISTS (SELECT 1 FROM taxonomy_field_groups WHERE definition @? '$[*].instructions')
    OR EXISTS (SELECT 1 FROM user_field_groups WHERE definition @? '$[*].instructions') THEN
    RAISE EXCEPTION 'retained field groups or field instructions require a verified pre-update backup';
  END IF;
  ALTER TABLE schema_versions DROP COLUMN field_groups;
END $$;
