-- Keep the site_users foreign key covered while extending its original
-- index to locate an actor's pending withdrawals without reading old jobs.
ALTER TABLE publication_schedules
  ADD INDEX publication_schedules_actor_withdrawal(site_id,actor_id,state,action),
  DROP INDEX site_id_2,
  ALGORITHM=INPLACE, LOCK=NONE;
