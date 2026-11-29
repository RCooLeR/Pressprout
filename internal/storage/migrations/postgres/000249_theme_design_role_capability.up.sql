ALTER TABLE site_roles
DROP CONSTRAINT site_roles_forms_capabilities,
ADD CONSTRAINT site_roles_design_capabilities CHECK (capabilities BETWEEN 0 AND 255 AND (capabilities=0 OR MOD(capabilities,2)=1));
