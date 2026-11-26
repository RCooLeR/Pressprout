DO $$
BEGIN
  IF EXISTS (SELECT 1 FROM discussion_policies WHERE editorial_override OR version<>1) THEN
    RAISE EXCEPTION 'retained visitor discussion state requires a verified pre-update backup';
  END IF;
  ALTER TABLE discussion_policies DROP COLUMN editorial_override, DROP COLUMN version;
END $$;
