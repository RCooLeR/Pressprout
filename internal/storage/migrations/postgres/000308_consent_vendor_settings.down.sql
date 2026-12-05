SET LOCAL lock_timeout = '5s';
SET LOCAL statement_timeout = '120s';
DO $$
BEGIN
 LOCK TABLE consent_settings,consent_policies IN ACCESS EXCLUSIVE MODE;
 IF EXISTS (SELECT 1 FROM consent_settings WHERE vendors_json IS NOT NULL OR services_json LIKE '%"tag_id"%')
  OR EXISTS (SELECT 1 FROM consent_policies WHERE policy_json::jsonb ? 'vendors' OR policy_json LIKE '%"tag_id"%') THEN
  RAISE EXCEPTION 'retained consent vendor settings require a verified pre-update backup';
 END IF;
 ALTER TABLE consent_settings DROP COLUMN vendors_json;
END $$;
