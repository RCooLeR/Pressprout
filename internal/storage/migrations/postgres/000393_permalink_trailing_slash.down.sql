DO $$
BEGIN
    LOCK TABLE site_permalink_settings IN ACCESS EXCLUSIVE MODE;
    LOCK TABLE reading_settings IN ACCESS SHARE MODE;
    IF EXISTS (SELECT 1 FROM site_permalink_settings WHERE trailing_slash) THEN
        RAISE EXCEPTION 'turn trailing slashes off before downgrading';
    END IF;
    IF EXISTS (SELECT 1 FROM reading_settings WHERE locales::text LIKE '%"address_code"%') THEN
        RAISE EXCEPTION 'remove language address codes before downgrading';
    END IF;
    ALTER TABLE site_permalink_settings DROP COLUMN trailing_slash;
END $$;
