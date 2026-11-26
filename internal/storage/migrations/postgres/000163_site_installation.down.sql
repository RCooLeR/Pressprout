DO $$
BEGIN
    LOCK TABLE site_installation IN ACCESS EXCLUSIVE MODE;
    IF EXISTS (SELECT 1 FROM site_installation) THEN
        RAISE EXCEPTION 'installed site identity requires a verified pre-update backup';
    END IF;
    DROP TABLE site_installation;
END $$;
