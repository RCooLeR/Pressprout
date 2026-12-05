-- Field-level permissions are gone: a capability holds its whole area. Refuse
-- the upgrade while a content type schema still names field edit roles.
DO $$
BEGIN
    LOCK TABLE schema_versions IN SHARE MODE;
    IF EXISTS (SELECT 1 FROM schema_versions WHERE has_editorial_field_roles) THEN
        RAISE EXCEPTION 'remove field edit roles from content types before upgrading';
    END IF;
    ALTER TABLE schema_versions DROP COLUMN has_editorial_field_roles;
END $$;
