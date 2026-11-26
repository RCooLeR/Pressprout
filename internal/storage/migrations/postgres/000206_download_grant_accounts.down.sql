DO $$
BEGIN
    LOCK TABLE download_grants IN ACCESS EXCLUSIVE MODE;
    IF EXISTS (SELECT 1 FROM download_grants WHERE account_id IS NOT NULL) THEN
        RAISE EXCEPTION 'retained account download quota data requires a verified pre-update backup';
    END IF;
    ALTER TABLE download_grants DROP CONSTRAINT download_grant_account_fk, DROP COLUMN account_id;
END $$;
