DO $$
BEGIN
  LOCK TABLE publication_schedules IN ACCESS EXCLUSIVE MODE;
  IF EXISTS (SELECT 1 FROM publication_schedules WHERE action<>'publish' OR expected_public_revision<>0 OR expected_publication_generation<>0 OR end_at IS NOT NULL OR window_started_at IS NOT NULL OR withdrawal_event_id IS NOT NULL) THEN
    RAISE EXCEPTION 'retained publication windows require a verified pre-update backup';
  END IF;
  ALTER TABLE publication_schedules
  DROP COLUMN action,
  DROP COLUMN expected_public_revision,
  DROP COLUMN expected_publication_generation,
  DROP COLUMN end_at,
  DROP COLUMN window_started_at,
  DROP COLUMN withdrawal_event_id;
END $$;

