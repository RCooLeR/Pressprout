-- require_no_personal_key_operation_event_actions
ALTER TABLE site_api_key_events DROP CHECK site_api_key_event_actions, ADD CONSTRAINT site_api_key_event_actions_legacy CHECK(action IN ('created','rotated','reduced','revoked','retired','restore_disarmed','owner_erased','read_prepared','save_committed','release_authorized','refused'));
