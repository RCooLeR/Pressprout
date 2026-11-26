ALTER TABLE site_roles
DROP CONSTRAINT site_roles_capabilities_check,
ADD CONSTRAINT site_roles_capabilities CHECK (capabilities BETWEEN 0 AND 31 AND (capabilities=0 OR MOD(capabilities,2)=1));
