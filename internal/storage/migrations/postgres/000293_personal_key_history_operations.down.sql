DO $$
BEGIN
 LOCK TABLE site_api_key_operations IN ACCESS EXCLUSIVE MODE;
 IF EXISTS(SELECT 1 FROM site_api_key_operations WHERE operation_id='history') THEN RAISE EXCEPTION 'retained history permission data requires a verified pre-update backup'; END IF;
 ALTER TABLE site_api_key_operations DROP CONSTRAINT site_api_key_history_operations, ADD CONSTRAINT site_api_key_history_operations_legacy CHECK(operation_id IN ('article','save'));
END $$;
