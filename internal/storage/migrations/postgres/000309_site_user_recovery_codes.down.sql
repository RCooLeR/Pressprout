DO $$
BEGIN
    LOCK TABLE site_user_recovery_codes IN ACCESS EXCLUSIVE MODE;
    IF EXISTS (SELECT 1 FROM site_user_recovery_codes) THEN
        RAISE EXCEPTION 'reset the authenticators that have recovery codes before downgrading';
    END IF;
    DROP TABLE site_user_recovery_codes;
END $$;
