SET LOCAL lock_timeout = '5s';
SET LOCAL statement_timeout = '120s';
DO $$
BEGIN
 LOCK TABLE consent_settings,consent_policies IN ACCESS EXCLUSIVE MODE;
 IF EXISTS (SELECT 1 FROM consent_settings WHERE regional_policy_json IS NOT NULL) OR EXISTS (SELECT 1 FROM consent_policies WHERE policy_json::jsonb ? 'regional') THEN
  RAISE EXCEPTION 'retained regional consent policy requires a verified pre-update backup';
 END IF;
 ALTER TABLE consent_settings DROP COLUMN regional_policy_json;
END $$;
