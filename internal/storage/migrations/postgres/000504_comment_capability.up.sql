-- Bit 20 adds comment (1048576) for editorial review comments separate from read-only view.
ALTER TABLE site_roles
    DROP CONSTRAINT site_roles_area_capabilities,
    ADD CONSTRAINT site_roles_area_capabilities CHECK (capabilities BETWEEN 0 AND 2097151);
