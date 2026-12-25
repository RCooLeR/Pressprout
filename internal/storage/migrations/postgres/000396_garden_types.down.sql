DO $$
BEGIN
    LOCK TABLE garden_types IN ACCESS EXCLUSIVE MODE;
    IF EXISTS (SELECT 1 FROM garden_types) THEN
        RAISE EXCEPTION 'remove per-garden type limits before downgrading';
    END IF;
    DROP TABLE garden_types;
END $$;
