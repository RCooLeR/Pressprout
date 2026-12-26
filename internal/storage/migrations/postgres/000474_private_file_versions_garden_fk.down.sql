DO $$
BEGIN
    LOCK TABLE private_file_versions IN ACCESS EXCLUSIVE MODE;
    LOCK TABLE gardens IN ACCESS SHARE MODE;
    IF EXISTS (
        SELECT 1 FROM private_file_versions v
        JOIN gardens g ON g.site_id = v.site_id AND g.garden_id = v.garden_id
        WHERE v.all_gardens OR g.main_slot IS NULL
    ) THEN
        RAISE EXCEPTION 'unshare media files and move non-main garden media files before downgrading';
    END IF;
    DROP INDEX private_file_garden_idx;
    ALTER TABLE private_file_versions
        DROP CONSTRAINT private_file_versions_garden_fkey,
        ALTER COLUMN garden_id DROP NOT NULL;
END $$;
