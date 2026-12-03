-- require_no_extended_personal_key_event_operations
ALTER TABLE site_api_key_events DROP CHECK site_api_key_exact_event_operations, MODIFY COLUMN operation_id VARBINARY(16) NOT NULL, ADD CONSTRAINT site_api_key_history_events CHECK(operation_id IN ('','article','save','history','unsupported'));
