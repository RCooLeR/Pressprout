ALTER TABLE site_roles
DROP CONSTRAINT site_roles_design_capabilities,
ADD CONSTRAINT site_roles_forms_capabilities CHECK (capabilities BETWEEN 0 AND 127 AND (capabilities=0 OR MOD(capabilities,2)=1));
