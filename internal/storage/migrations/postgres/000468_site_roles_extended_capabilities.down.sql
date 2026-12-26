DO $$ BEGIN
    IF EXISTS (SELECT 1 FROM site_roles WHERE capabilities > 65535) THEN
        RAISE EXCEPTION 'remove view, own_content, review or trash capabilities from custom roles before downgrading';
    END IF;
END $$;
ALTER TABLE site_roles
    DROP CONSTRAINT site_roles_area_capabilities,
    ADD CONSTRAINT site_roles_area_capabilities CHECK (capabilities BETWEEN 0 AND 65535);
