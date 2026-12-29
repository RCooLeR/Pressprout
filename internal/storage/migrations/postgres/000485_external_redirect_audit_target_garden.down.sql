DO $$
BEGIN
    LOCK TABLE external_redirect_audit IN ACCESS EXCLUSIVE MODE;
    IF EXISTS (SELECT 1 FROM external_redirect_audit WHERE target_garden_id IS NOT NULL) THEN
        RAISE EXCEPTION 'the history of redirect rules into other gardens requires a verified pre-update backup';
    END IF;
    ALTER TABLE external_redirect_audit DROP COLUMN target_garden_id;
END $$;
