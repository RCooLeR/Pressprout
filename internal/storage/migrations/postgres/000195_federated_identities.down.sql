DO $$
BEGIN
    LOCK TABLE federated_identities IN ACCESS EXCLUSIVE MODE;
    IF EXISTS (SELECT 1 FROM federated_identities) THEN
        RAISE EXCEPTION 'federated identities require a verified pre-update backup';
    END IF;
    DROP TABLE federated_identities;
END $$;
