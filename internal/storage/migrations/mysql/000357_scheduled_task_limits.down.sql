ALTER TABLE scheduled_tasks
    DROP COLUMN timeout_seconds,
    DROP COLUMN max_attempts;
