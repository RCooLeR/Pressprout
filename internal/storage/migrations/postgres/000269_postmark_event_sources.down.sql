DO $$ BEGIN
LOCK TABLE postmark_event_sources IN ACCESS EXCLUSIVE MODE;
IF EXISTS (SELECT 1 FROM postmark_event_sources) THEN RAISE EXCEPTION 'retained Postmark event configuration requires a verified pre-update backup'; END IF;
DROP TABLE postmark_event_sources;
END $$;
