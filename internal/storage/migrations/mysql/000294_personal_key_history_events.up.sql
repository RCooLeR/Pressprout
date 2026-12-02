ALTER TABLE site_api_key_events DROP CHECK {{legacy_personal_key_events}}, ADD CONSTRAINT site_api_key_history_events CHECK(operation_id IN ('','article','save','unsupported','history'));
