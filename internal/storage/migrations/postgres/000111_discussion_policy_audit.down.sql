DO $$
BEGIN
  IF EXISTS (SELECT 1 FROM discussion_policy_audit) THEN
    RAISE EXCEPTION 'retained visitor discussion state requires a verified pre-update backup';
  END IF;
  DROP TABLE discussion_policy_audit;
END $$;
