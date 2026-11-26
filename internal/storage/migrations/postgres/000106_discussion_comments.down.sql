DO $$
BEGIN
  IF EXISTS (SELECT 1 FROM discussion_comments) THEN
    RAISE EXCEPTION 'retained discussion state requires a verified pre-update backup';
  END IF;
  DROP TABLE discussion_comments;
END $$;
