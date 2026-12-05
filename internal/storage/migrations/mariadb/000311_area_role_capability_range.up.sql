-- require_no_reading_only_roles
ALTER TABLE site_roles
MODIFY COLUMN capabilities SMALLINT NOT NULL CHECK (capabilities BETWEEN 0 AND 8191);
