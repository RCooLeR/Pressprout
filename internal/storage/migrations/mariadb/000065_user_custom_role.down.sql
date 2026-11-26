ALTER TABLE site_users
DROP CONSTRAINT site_users_distinct_roles,
MODIFY COLUMN role VARCHAR(16) NOT NULL CHECK (role IN ('admin','editor','translator','publisher')),
DROP COLUMN custom_role;
