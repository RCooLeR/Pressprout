DO $$
BEGIN
  IF EXISTS (SELECT 1 FROM schema_versions WHERE definition @> '[{"reference_list":true,"reference_editor":"image"}]'::jsonb) THEN
    RAISE EXCEPTION 'retained image gallery fields require a verified pre-update backup';
  END IF;
  DROP TABLE revision_gallery_images;
END $$;
