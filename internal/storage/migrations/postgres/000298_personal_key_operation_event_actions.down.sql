DO $$ BEGIN
 IF EXISTS(SELECT 1 FROM site_api_key_events WHERE action IN ('operation_prepared','operation_committed')) THEN RAISE EXCEPTION 'retained operation audit actions require a verified pre-update backup'; END IF;
 ALTER TABLE site_api_key_events DROP CONSTRAINT site_api_key_event_actions, ADD CONSTRAINT site_api_key_event_actions_legacy CHECK(action IN ('created','rotated','reduced','revoked','retired','restore_disarmed','owner_erased','read_prepared','save_committed','release_authorized','refused'));
END $$;
