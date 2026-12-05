DO $$
BEGIN
    LOCK TABLE site_section_types IN ACCESS EXCLUSIVE MODE;
    IF EXISTS (SELECT 1 FROM site_section_types) THEN
        RAISE EXCEPTION 'retained site section types require a verified pre-update backup';
    END IF;
    DROP TABLE site_section_types;
END $$;
