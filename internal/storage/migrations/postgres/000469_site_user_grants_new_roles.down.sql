DO $$ BEGIN
    IF EXISTS (SELECT 1 FROM site_user_grants WHERE role IN ('viewer', 'author', 'reviewer', 'garden_admin')) THEN
        RAISE EXCEPTION 'remove viewer, author, reviewer or garden_admin grants before downgrading';
    END IF;
END $$;
ALTER TABLE site_user_grants
    DROP CONSTRAINT site_user_grants_builtin_roles,
    ADD CONSTRAINT site_user_grants_builtin_roles CHECK (role IS NULL OR role IN ('admin', 'editor', 'translator', 'publisher'));
