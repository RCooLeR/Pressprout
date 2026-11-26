DO $$
BEGIN
  IF EXISTS (SELECT 1 FROM discussion_submission_limits) OR EXISTS (SELECT 1 FROM discussion_submission_receipts)
    OR EXISTS (SELECT 1 FROM discussion_policy_audit) OR EXISTS (SELECT 1 FROM discussion_policies WHERE editorial_override OR version<>1) THEN
    RAISE EXCEPTION 'retained visitor discussion state requires a verified pre-update backup';
  END IF;
  DROP TABLE discussion_submission_limits;
END $$;
