ALTER TABLE site_roles
DROP CHECK site_roles_chk_1,
ADD CONSTRAINT site_roles_capabilities CHECK (capabilities BETWEEN 0 AND 31 AND (capabilities=0 OR MOD(capabilities,2)=1));
