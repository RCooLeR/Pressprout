ALTER TABLE scheduled_tasks
    ADD COLUMN max_attempts INT NOT NULL DEFAULT 5,
    ADD COLUMN timeout_seconds INT NOT NULL DEFAULT 60;
