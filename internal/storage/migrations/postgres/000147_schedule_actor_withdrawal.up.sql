-- Only pending withdrawals can prevent account erasure. Leave the worker's
-- due-time index available for claiming the next schedule across all actors.
CREATE INDEX CONCURRENTLY publication_schedules_actor_withdrawal
ON publication_schedules(site_id,actor_id)
WHERE state='pending' AND action='withdraw';
