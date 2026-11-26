DO $$
BEGIN
    LOCK TABLE network_sites IN ACCESS EXCLUSIVE MODE;
    IF EXISTS (SELECT 1 FROM network_sites) THEN
        RAISE EXCEPTION 'network directory settings require a verified pre-update backup';
    END IF;
    DROP TABLE network_sites;
END $$;
