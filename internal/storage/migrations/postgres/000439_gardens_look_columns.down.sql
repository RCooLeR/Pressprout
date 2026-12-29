DO $$
BEGIN
    LOCK TABLE gardens IN ACCESS EXCLUSIVE MODE;
    IF EXISTS (SELECT 1 FROM gardens WHERE layout_key <> '' OR token_set <> '' OR navigation_mode <> '' OR menu_key <> '') THEN
        RAISE EXCEPTION 'remove per-garden look settings before downgrading';
    END IF;
    ALTER TABLE gardens
        DROP CONSTRAINT gardens_nav_menu_check,
        DROP CONSTRAINT gardens_nav_mode_check,
        DROP COLUMN menu_key,
        DROP COLUMN navigation_mode,
        DROP COLUMN token_set,
        DROP COLUMN layout_key;
END $$;
