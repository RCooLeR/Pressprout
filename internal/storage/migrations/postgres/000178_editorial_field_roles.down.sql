DO $$
BEGIN
    LOCK TABLE schema_versions IN ACCESS EXCLUSIVE MODE;
    IF EXISTS (SELECT 1 FROM schema_versions WHERE has_editorial_field_roles) THEN
        RAISE EXCEPTION 'retained editorial field policies require a verified pre-update backup';
    END IF;
    ALTER TABLE schema_versions DROP COLUMN has_editorial_field_roles;
END $$;
