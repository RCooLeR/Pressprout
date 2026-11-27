DO $$
BEGIN
    LOCK TABLE site_user_totp IN ACCESS EXCLUSIVE MODE;
    IF EXISTS (SELECT 1 FROM site_user_totp) THEN
        RAISE EXCEPTION 'disable enrolled TOTP factors before downgrading';
    END IF;
    DROP TABLE site_user_totp;
END $$;
