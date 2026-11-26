ALTER TABLE site_users
ALTER COLUMN role DROP NOT NULL,
ADD COLUMN custom_role VARCHAR(48) COLLATE "C",
ADD CONSTRAINT site_users_distinct_roles CHECK ((role IS NULL) <> (custom_role IS NULL));
