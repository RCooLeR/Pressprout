DO $$
BEGIN
    LOCK TABLE site_announcements IN ACCESS EXCLUSIVE MODE;
    IF EXISTS (SELECT 1 FROM site_announcements WHERE items <> '[]'::jsonb) THEN
        RAISE EXCEPTION 'remove announcements before downgrading';
    END IF;
    DROP TABLE site_announcements;
END $$;
