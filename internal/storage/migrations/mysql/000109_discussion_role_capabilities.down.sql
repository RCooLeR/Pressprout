-- require_no_discussion
ALTER TABLE site_roles
DROP CHECK site_roles_capabilities,
ADD CONSTRAINT site_roles_chk_1 CHECK (capabilities BETWEEN 0 AND 15 AND (capabilities=0 OR MOD(capabilities,2)=1));
