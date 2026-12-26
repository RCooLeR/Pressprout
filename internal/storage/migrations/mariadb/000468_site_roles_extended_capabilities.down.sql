-- require_no_extended_role_capabilities
ALTER TABLE site_roles
    MODIFY COLUMN capabilities INT NOT NULL CHECK (capabilities BETWEEN 0 AND 65535);
