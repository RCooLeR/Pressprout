DO $$
BEGIN
    LOCK TABLE taxonomy_field_editions IN ACCESS EXCLUSIVE MODE;
    IF EXISTS (SELECT 1 FROM taxonomy_field_editions) THEN
        RAISE EXCEPTION 'retained taxonomy fields require a verified pre-update backup';
    END IF;
    DROP TABLE taxonomy_field_editions;
END $$;
