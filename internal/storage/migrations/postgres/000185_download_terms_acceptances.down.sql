DO $$
BEGIN
    LOCK TABLE download_terms_acceptances IN ACCESS EXCLUSIVE MODE;
    IF EXISTS (SELECT 1 FROM download_terms_acceptances) THEN
        RAISE EXCEPTION 'retained download terms receipts require a verified pre-update backup';
    END IF;
    DROP TABLE download_terms_acceptances;
END $$;
