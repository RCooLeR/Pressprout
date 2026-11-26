DO $$
BEGIN
  LOCK TABLE schema_versions, site_option_pages, taxonomy_field_groups, user_field_groups IN ACCESS EXCLUSIVE MODE;
  IF EXISTS (SELECT 1 FROM schema_versions WHERE definition @> '[{"text_editor":"color"}]'::jsonb)
    OR EXISTS (SELECT 1 FROM site_option_pages WHERE definition @> '[{"text_editor":"color"}]'::jsonb)
    OR EXISTS (SELECT 1 FROM taxonomy_field_groups WHERE definition @> '[{"text_editor":"color"}]'::jsonb)
    OR EXISTS (SELECT 1 FROM user_field_groups WHERE definition @> '[{"text_editor":"color"}]'::jsonb) THEN
    RAISE EXCEPTION 'retained color fields require a verified pre-update backup';
  END IF;
END $$;
