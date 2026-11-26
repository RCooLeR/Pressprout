ALTER TABLE publication_schedules
  ADD COLUMN action VARCHAR(8) NOT NULL DEFAULT 'publish',
  ADD COLUMN expected_public_revision BIGINT NOT NULL DEFAULT 0,
  ADD COLUMN expected_publication_generation BIGINT NOT NULL DEFAULT 0,
  ADD COLUMN end_at DATETIME(6),
  ADD COLUMN window_started_at DATETIME(6),
  ADD COLUMN withdrawal_event_id BINARY(16);

