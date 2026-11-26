DO $$
BEGIN
    LOCK TABLE preview_grants IN ACCESS EXCLUSIVE MODE;
    IF EXISTS (SELECT 1 FROM preview_grants WHERE flexible_row_id IS NOT NULL) THEN
        RAISE EXCEPTION 'revoke flexible row preview grants before downgrading';
    END IF;
    ALTER TABLE preview_grants DROP COLUMN flexible_row_id;
END $$;
