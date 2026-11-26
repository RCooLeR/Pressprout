DO $$
BEGIN
  IF EXISTS (SELECT 1 FROM discussion_comments)
    OR EXISTS (SELECT 1 FROM discussion_policies)
    OR EXISTS (SELECT 1 FROM discussion_moderation_audit)
    OR EXISTS (SELECT 1 FROM site_roles WHERE capabilities>=16) THEN
    RAISE EXCEPTION 'retained discussion state requires a verified pre-update backup';
  END IF;
  ALTER TABLE site_roles
  DROP CONSTRAINT site_roles_capabilities,
  ADD CONSTRAINT site_roles_capabilities_check CHECK (capabilities BETWEEN 0 AND 15 AND (capabilities=0 OR MOD(capabilities,2)=1));
END $$;
