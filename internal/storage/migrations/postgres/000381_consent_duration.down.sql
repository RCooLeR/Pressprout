DO $$
BEGIN
    LOCK TABLE consent_settings IN ACCESS EXCLUSIVE MODE;
    IF EXISTS (SELECT 1 FROM consent_settings WHERE remember_until_change) THEN
        RAISE EXCEPTION 'switch to timed consent before downgrading';
    END IF;
    ALTER TABLE consent_settings DROP COLUMN remember_until_change;
END $$;
