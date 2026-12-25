DO $$
BEGIN
    LOCK TABLE gardens IN ACCESS EXCLUSIVE MODE;
    IF EXISTS (SELECT 1 FROM gardens WHERE main_slot IS NULL OR address <> '' OR state <> 'open') THEN
        RAISE EXCEPTION 'remove additional gardens before downgrading';
    END IF;
    DROP TABLE gardens;
END $$;
