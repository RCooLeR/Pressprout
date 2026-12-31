-- require_no_comment_role_capability
ALTER TABLE site_roles
    DROP CHECK site_roles_area_capabilities,
    ADD CONSTRAINT site_roles_area_capabilities CHECK (capabilities BETWEEN 0 AND 1048575);
