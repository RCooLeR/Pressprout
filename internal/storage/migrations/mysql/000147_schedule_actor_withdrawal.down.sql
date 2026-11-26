ALTER TABLE publication_schedules
  ADD INDEX site_id_2(site_id,actor_id),
  DROP INDEX publication_schedules_actor_withdrawal,
  ALGORITHM=INPLACE, LOCK=NONE;
