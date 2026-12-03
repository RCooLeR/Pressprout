-- require_no_extended_personal_key_operations
ALTER TABLE site_api_key_operations DROP CHECK site_api_key_exact_operation_ids, DROP COLUMN semantic_version, MODIFY COLUMN operation_id VARBINARY(16) NOT NULL, ADD CONSTRAINT site_api_key_history_operations CHECK(operation_id IN ('article','save','history'));
