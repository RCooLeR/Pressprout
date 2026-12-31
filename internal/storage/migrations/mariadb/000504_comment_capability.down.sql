-- require_no_comment_role_capability
ALTER TABLE site_roles
    MODIFY COLUMN capabilities INT NOT NULL CHECK (capabilities BETWEEN 0 AND 1048575);
