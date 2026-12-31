DO $$ BEGIN
 LOCK TABLE site_user_grant_changes IN ACCESS EXCLUSIVE MODE;
 IF EXISTS (SELECT 1 FROM site_user_grant_changes WHERE actor_source <> 'operator' OR actor_id IS NULL) THEN
  RAISE EXCEPTION 'OIDC grant history requires a verified pre-update backup before downgrading';
 END IF;
ALTER TABLE site_user_grant_changes DROP CONSTRAINT site_user_grant_changes_actor_source, ALTER COLUMN actor_id SET NOT NULL;
END $$;
