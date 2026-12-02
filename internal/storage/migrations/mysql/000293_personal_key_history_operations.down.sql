-- require_no_personal_key_history_operations
ALTER TABLE site_api_key_operations DROP CHECK site_api_key_history_operations, ADD CONSTRAINT site_api_key_history_operations_legacy CHECK(operation_id IN ('article','save'));
