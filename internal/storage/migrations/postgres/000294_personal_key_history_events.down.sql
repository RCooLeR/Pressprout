DO $$
BEGIN
 LOCK TABLE site_api_key_events IN ACCESS EXCLUSIVE MODE;
 IF EXISTS(SELECT 1 FROM site_api_key_events WHERE operation_id='history') THEN RAISE EXCEPTION 'retained history permission data requires a verified pre-update backup'; END IF;
 ALTER TABLE site_api_key_events DROP CONSTRAINT site_api_key_history_events, ADD CONSTRAINT site_api_key_history_events_legacy CHECK(operation_id IN ('','article','save','unsupported'));
END $$;
