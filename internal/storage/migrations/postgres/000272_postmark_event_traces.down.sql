DO $$ BEGIN
LOCK TABLE postmark_event_traces IN ACCESS EXCLUSIVE MODE;
IF EXISTS (SELECT 1 FROM postmark_event_traces) THEN RAISE EXCEPTION 'retained Postmark event traces require a verified pre-update backup'; END IF;
DROP TABLE postmark_event_traces;
END $$;
