DO $$ BEGIN
 IF EXISTS(SELECT 1 FROM site_api_key_operations WHERE operation_id NOT IN ('article','save','history') OR semantic_version<>1) THEN RAISE EXCEPTION 'retained exact operation permissions require a verified pre-update backup'; END IF;
 ALTER TABLE site_api_key_operations DROP CONSTRAINT site_api_key_exact_operation_ids, DROP COLUMN semantic_version, ALTER COLUMN operation_id TYPE VARCHAR(16) COLLATE "C", ADD CONSTRAINT site_api_key_history_operations CHECK(operation_id IN ('article','save','history'));
END $$;
