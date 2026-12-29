DO $$ BEGIN
    IF EXISTS (SELECT 1 FROM page_tree WHERE OCTET_LENGTH(ancestry) > 400) THEN
        RAISE EXCEPTION 'reduce page tree depth to fit within 400-byte ancestry before downgrading';
    END IF;
END $$;
ALTER TABLE page_tree ALTER COLUMN ancestry TYPE VARCHAR(400);
