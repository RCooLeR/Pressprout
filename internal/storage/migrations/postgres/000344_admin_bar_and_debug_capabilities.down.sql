DO $$
BEGIN
    LOCK TABLE site_roles IN ACCESS EXCLUSIVE MODE;
    IF EXISTS (SELECT 1 FROM site_roles WHERE capabilities >= 16384) THEN
        RAISE EXCEPTION 'remove the admin_bar and debug_bar capabilities from custom roles before downgrading';
    END IF;
    ALTER TABLE site_roles
    DROP CONSTRAINT site_roles_area_capabilities,
    ADD CONSTRAINT site_roles_area_capabilities CHECK (capabilities BETWEEN 0 AND 16383);
END $$;
