DO $$
BEGIN
  IF EXISTS (SELECT 1 FROM published_items WHERE updated_at<>published_at) THEN
    RAISE EXCEPTION 'retained WordPress publication update times require a verified pre-update backup';
  END IF;
  ALTER TABLE published_items DROP COLUMN updated_at;
END $$;
