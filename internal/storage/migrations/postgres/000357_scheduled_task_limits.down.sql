ALTER TABLE scheduled_tasks
    DROP COLUMN IF EXISTS timeout_seconds,
    DROP COLUMN IF EXISTS max_attempts;
