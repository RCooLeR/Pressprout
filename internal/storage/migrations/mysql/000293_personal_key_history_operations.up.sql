ALTER TABLE site_api_key_operations DROP CHECK {{legacy_personal_key_operations}}, ADD CONSTRAINT site_api_key_history_operations CHECK(operation_id IN ('article','save','history'));
