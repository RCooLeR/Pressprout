DO $$
BEGIN
    LOCK TABLE mail_failure_alerts IN ACCESS EXCLUSIVE MODE;
    IF EXISTS (SELECT 1 FROM mail_failure_alerts) THEN
        RAISE EXCEPTION 'retained mail failure alerts require a verified pre-update backup';
    END IF;
    DROP TABLE mail_failure_alerts;
END $$;
