DO $$
BEGIN
    LOCK TABLE section_public_approvals IN ACCESS EXCLUSIVE MODE;
    LOCK TABLE gardens IN ACCESS SHARE MODE;
    IF EXISTS (
        SELECT 1 FROM section_public_approvals p
        JOIN gardens g ON g.site_id = p.site_id AND g.garden_id = p.garden_id
        WHERE p.all_gardens OR g.main_slot IS NULL
    ) THEN
        RAISE EXCEPTION 'unshare reusable sections and move non-main garden reusable sections before downgrading';
    END IF;
    DROP INDEX section_approvals_garden_idx;
    ALTER TABLE section_public_approvals
        DROP CONSTRAINT section_approvals_garden_fkey,
        ALTER COLUMN garden_id DROP NOT NULL;
END $$;
