ALTER TABLE site_users
MODIFY COLUMN role VARCHAR(16) NULL CHECK (role IN ('admin','editor','translator','publisher')),
ADD COLUMN custom_role VARBINARY(48),
ADD CONSTRAINT site_users_distinct_roles CHECK ((role IS NULL) <> (custom_role IS NULL));
