-- require_no_theme_design_roles
ALTER TABLE site_roles
MODIFY COLUMN capabilities SMALLINT NOT NULL CHECK (capabilities BETWEEN 0 AND 127 AND (capabilities=0 OR MOD(capabilities,2)=1));
