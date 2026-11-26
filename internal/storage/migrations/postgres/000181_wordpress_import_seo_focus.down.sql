DO $$
BEGIN
    LOCK TABLE wordpress_import_items IN ACCESS EXCLUSIVE MODE;
    IF EXISTS (SELECT 1 FROM wordpress_import_items WHERE seo_focus_version IS NOT NULL) THEN
        RAISE EXCEPTION 'retained WordPress SEO focus checkpoints require a verified pre-update backup';
    END IF;
    ALTER TABLE wordpress_import_items DROP COLUMN seo_focus_version;
END $$;
