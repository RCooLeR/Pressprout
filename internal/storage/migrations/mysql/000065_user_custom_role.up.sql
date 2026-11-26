ALTER TABLE site_users
DROP CONSTRAINT site_users_chk_2,
MODIFY COLUMN role VARCHAR(16) NULL,
ADD COLUMN custom_role VARBINARY(48),
ADD CONSTRAINT site_users_builtin_roles CHECK (role IN ('admin','editor','translator','publisher')),
ADD CONSTRAINT site_users_distinct_roles CHECK ((role IS NULL) <> (custom_role IS NULL));
