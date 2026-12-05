ALTER TABLE site_roles
MODIFY COLUMN capabilities SMALLINT NOT NULL CHECK (capabilities BETWEEN 0 AND 255 AND (capabilities=0 OR MOD(capabilities,2)=1));
