-- require_no_extended_role_capabilities
ALTER TABLE site_roles
    DROP CHECK site_roles_area_capabilities,
    ADD CONSTRAINT site_roles_area_capabilities CHECK (capabilities BETWEEN 0 AND 65535);
