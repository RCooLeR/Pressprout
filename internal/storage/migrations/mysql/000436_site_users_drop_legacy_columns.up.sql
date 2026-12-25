ALTER TABLE site_users
    DROP INDEX site_users_custom_role_idx,
    DROP COLUMN role,
    DROP COLUMN custom_role,
    DROP COLUMN locale;
