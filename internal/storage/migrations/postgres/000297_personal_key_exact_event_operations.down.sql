DO $$ BEGIN
 IF EXISTS(SELECT 1 FROM site_api_key_events WHERE operation_id NOT IN ('','article','save','history','unsupported')) THEN RAISE EXCEPTION 'retained exact operation audit data require a verified pre-update backup'; END IF;
 ALTER TABLE site_api_key_events DROP CONSTRAINT site_api_key_exact_event_operations, ALTER COLUMN operation_id TYPE VARCHAR(16) COLLATE "C", ADD CONSTRAINT site_api_key_history_events CHECK(operation_id IN ('','article','save','history','unsupported'));
END $$;
