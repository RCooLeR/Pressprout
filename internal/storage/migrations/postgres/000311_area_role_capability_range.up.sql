-- Schema 312 maps custom roles onto area capabilities. Reading and previewing
-- drafts come with content, SEO or publishing, so a role that only reads has
-- no area to become.
DO $$
BEGIN
    LOCK TABLE site_roles IN ACCESS EXCLUSIVE MODE;
    IF EXISTS (SELECT 1 FROM site_roles WHERE capabilities IN (1,5)) THEN
        RAISE EXCEPTION 'give custom roles that only read or preview drafts an editing, publishing or other capability, or remove them, before upgrading';
    END IF;
    ALTER TABLE site_roles DROP CONSTRAINT site_roles_design_capabilities;
    ALTER TABLE site_roles ADD CONSTRAINT site_roles_area_capabilities CHECK (capabilities BETWEEN 0 AND 8191);
END $$;
