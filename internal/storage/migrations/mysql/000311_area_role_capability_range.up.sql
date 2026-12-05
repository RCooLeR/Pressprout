-- require_no_reading_only_roles
ALTER TABLE site_roles
DROP CHECK site_roles_design_capabilities,
ADD CONSTRAINT site_roles_area_capabilities CHECK (capabilities BETWEEN 0 AND 8191);
