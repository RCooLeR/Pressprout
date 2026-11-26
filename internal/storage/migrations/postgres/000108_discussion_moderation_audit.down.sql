DO $$
BEGIN
  IF EXISTS (SELECT 1 FROM discussion_moderation_audit) THEN
    RAISE EXCEPTION 'retained discussion state requires a verified pre-update backup';
  END IF;
  DROP TABLE discussion_moderation_audit;
END $$;
