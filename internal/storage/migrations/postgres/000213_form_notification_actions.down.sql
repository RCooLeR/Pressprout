DO $$
BEGIN
    LOCK TABLE form_notification_actions IN ACCESS EXCLUSIVE MODE;
    IF EXISTS (SELECT 1 FROM form_notification_actions) THEN
        RAISE EXCEPTION 'retained form notification actions require a verified pre-update backup';
    END IF;
    DROP TABLE form_notification_actions;
END $$;
