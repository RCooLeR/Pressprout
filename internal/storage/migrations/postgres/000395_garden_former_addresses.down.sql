DO $$
BEGIN
    LOCK TABLE garden_former_addresses IN ACCESS EXCLUSIVE MODE;
    IF EXISTS (SELECT 1 FROM garden_former_addresses) THEN
        RAISE EXCEPTION 'remove garden former addresses before downgrading';
    END IF;
    DROP TABLE garden_former_addresses;
END $$;
