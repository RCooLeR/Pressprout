DO $$
BEGIN
    LOCK TABLE network_site_origins IN ACCESS EXCLUSIVE MODE;
    IF EXISTS (SELECT 1 FROM network_site_origins) THEN
        RAISE EXCEPTION 'network directory settings require a verified pre-update backup';
    END IF;
    DROP TABLE network_site_origins;
END $$;
