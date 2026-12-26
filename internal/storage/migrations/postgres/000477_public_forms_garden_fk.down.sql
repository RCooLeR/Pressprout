DO $$
BEGIN
    LOCK TABLE public_forms IN ACCESS EXCLUSIVE MODE;
    LOCK TABLE gardens IN ACCESS SHARE MODE;
    IF EXISTS (
        SELECT 1 FROM public_forms f
        JOIN gardens g ON g.site_id = f.site_id AND g.garden_id = f.garden_id
        WHERE f.all_gardens OR g.main_slot IS NULL
    ) THEN
        RAISE EXCEPTION 'unshare forms and move non-main garden forms before downgrading';
    END IF;
    DROP INDEX public_forms_garden_idx;
    ALTER TABLE public_forms
        DROP CONSTRAINT public_forms_garden_fkey,
        ALTER COLUMN garden_id DROP NOT NULL;
END $$;
