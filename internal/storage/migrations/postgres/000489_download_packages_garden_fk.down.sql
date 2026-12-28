DO $$
BEGIN
    LOCK TABLE download_packages IN ACCESS EXCLUSIVE MODE;
    LOCK TABLE gardens, content_items IN ACCESS SHARE MODE;
    -- A later upgrade finds the garden again only through the page of a package.
    IF EXISTS (
        SELECT 1 FROM download_packages p
        JOIN gardens g ON g.site_id = p.site_id AND g.garden_id = p.garden_id
        WHERE g.main_slot IS NULL AND NOT EXISTS (
            SELECT 1 FROM content_items i WHERE i.site_id = p.site_id AND i.content_id = p.content_id AND i.garden_id = p.garden_id)
    ) THEN
        RAISE EXCEPTION 'revoke and recreate non-main garden downloads in the main garden before downgrading';
    END IF;
    DROP INDEX download_packages_garden_idx;
    ALTER TABLE download_packages
        DROP CONSTRAINT download_packages_garden_fkey,
        ALTER COLUMN garden_id DROP NOT NULL;
END $$;
