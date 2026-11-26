DO $$
BEGIN
    LOCK TABLE site_option_editions IN ACCESS EXCLUSIVE MODE;
    IF EXISTS (SELECT 1 FROM site_option_editions) THEN
        RAISE EXCEPTION 'retained site option pages or editions require a verified pre-update backup';
    END IF;
    DROP TABLE site_option_editions;
END $$;
