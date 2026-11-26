-- require_no_form_review_roles
ALTER TABLE site_roles
MODIFY COLUMN capabilities SMALLINT NOT NULL CHECK (capabilities BETWEEN 0 AND 63 AND (capabilities=0 OR MOD(capabilities,2)=1));
