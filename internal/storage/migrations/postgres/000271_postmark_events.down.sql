DO $$ BEGIN
LOCK TABLE postmark_events IN ACCESS EXCLUSIVE MODE;
IF EXISTS (SELECT 1 FROM postmark_events) THEN RAISE EXCEPTION 'retained Postmark events require a verified pre-update backup'; END IF;
DROP TABLE postmark_events;
END $$;
