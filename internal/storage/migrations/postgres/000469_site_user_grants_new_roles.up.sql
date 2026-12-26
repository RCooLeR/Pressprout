ALTER TABLE site_user_grants
    DROP CONSTRAINT site_user_grants_builtin_roles,
    ADD CONSTRAINT site_user_grants_builtin_roles CHECK (role IS NULL OR role IN ('admin', 'editor', 'translator', 'publisher', 'viewer', 'author', 'reviewer', 'garden_admin'));
