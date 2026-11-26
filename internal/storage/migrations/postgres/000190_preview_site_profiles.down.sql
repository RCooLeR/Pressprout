DO $$
BEGIN
    LOCK TABLE preview_grants IN ACCESS EXCLUSIVE MODE;
    IF EXISTS (SELECT 1 FROM preview_grants WHERE OCTET_LENGTH(site_title)>0 OR OCTET_LENGTH(tagline)>0) THEN
        RAISE EXCEPTION 'revoke branded preview grants before downgrading';
    END IF;
    ALTER TABLE preview_grants DROP COLUMN site_title, DROP COLUMN tagline;
END $$;
