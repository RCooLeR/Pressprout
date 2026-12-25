DO $$
BEGIN
    LOCK TABLE translation_groups IN ACCESS EXCLUSIVE MODE;
    LOCK TABLE gardens IN ACCESS SHARE MODE;
    IF EXISTS (
        SELECT 1 FROM translation_groups tg
        JOIN gardens g ON g.site_id = tg.site_id AND g.garden_id = tg.garden_id
        WHERE g.main_slot IS NULL
    ) THEN
        RAISE EXCEPTION 'move or remove non-main garden articles before downgrading';
    END IF;
    ALTER TABLE translation_groups
        DROP CONSTRAINT translation_groups_garden_fkey,
        DROP CONSTRAINT translation_groups_garden_unique,
        ALTER COLUMN garden_id DROP NOT NULL;
END $$;
