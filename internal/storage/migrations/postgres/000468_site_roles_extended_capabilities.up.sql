-- Bits 16..19 add view (65536), own_content (131072), review (262144), and trash (524288).
ALTER TABLE site_roles
    DROP CONSTRAINT site_roles_area_capabilities,
    ADD CONSTRAINT site_roles_area_capabilities CHECK (capabilities BETWEEN 0 AND 1048575);
