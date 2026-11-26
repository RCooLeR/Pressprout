ALTER TABLE site_roles
DROP CHECK site_roles_forms_capabilities,
ADD CONSTRAINT site_roles_theme_capabilities CHECK (capabilities BETWEEN 0 AND 63 AND (capabilities=0 OR MOD(capabilities,2)=1));
