-- require_no_publication_windows
ALTER TABLE publication_schedules
  DROP COLUMN action,
  DROP COLUMN expected_public_revision,
  DROP COLUMN expected_publication_generation,
  DROP COLUMN end_at,
  DROP COLUMN window_started_at,
  DROP COLUMN withdrawal_event_id;

