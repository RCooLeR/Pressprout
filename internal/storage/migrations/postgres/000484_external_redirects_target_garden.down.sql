DO $$
BEGIN
    LOCK TABLE external_redirects IN ACCESS EXCLUSIVE MODE;
    IF EXISTS (SELECT 1 FROM external_redirects WHERE target_garden_id IS NOT NULL) THEN
        RAISE EXCEPTION 'replace redirect rules into other gardens before downgrading';
    END IF;
    ALTER TABLE external_redirects DROP COLUMN target_garden_id;
END $$;
