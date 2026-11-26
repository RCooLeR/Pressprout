DO $$
BEGIN
    LOCK TABLE network_provisions IN ACCESS EXCLUSIVE MODE;
    IF EXISTS (SELECT 1 FROM network_provisions) THEN
        RAISE EXCEPTION 'network provisioning records require a verified pre-update backup';
    END IF;
    DROP TABLE network_provisions;
END $$;
