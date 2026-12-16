DO $$
BEGIN
 LOCK TABLE audit_entries IN ACCESS EXCLUSIVE MODE;
 IF EXISTS (SELECT 1 FROM audit_entries WHERE redirect_details IS NOT NULL) THEN
  RAISE EXCEPTION 'redirect audit details require a verified pre-update backup';
 END IF;
ALTER TABLE audit_entries DROP COLUMN redirect_details;
END $$;
