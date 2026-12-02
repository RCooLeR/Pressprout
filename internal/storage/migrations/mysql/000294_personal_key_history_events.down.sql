-- require_no_personal_key_history_events
ALTER TABLE site_api_key_events DROP CHECK site_api_key_history_events, ADD CONSTRAINT site_api_key_history_events_legacy CHECK(operation_id IN ('','article','save','unsupported'));
