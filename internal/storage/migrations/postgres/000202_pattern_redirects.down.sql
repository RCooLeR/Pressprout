DO $$
BEGIN
    LOCK TABLE pattern_redirects IN ACCESS EXCLUSIVE MODE;
    IF EXISTS (SELECT 1 FROM pattern_redirects) THEN
        RAISE EXCEPTION 'retained pattern redirect versions require a verified pre-update backup';
    END IF;
    DROP TABLE pattern_redirects;
END $$;
