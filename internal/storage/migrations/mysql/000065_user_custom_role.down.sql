ALTER TABLE site_users
DROP CONSTRAINT site_users_builtin_roles, DROP CONSTRAINT site_users_distinct_roles,
MODIFY COLUMN role VARCHAR(16) NOT NULL, DROP COLUMN custom_role,
ADD CONSTRAINT site_users_chk_2 CHECK (role IN ('admin','editor','translator','publisher'));
