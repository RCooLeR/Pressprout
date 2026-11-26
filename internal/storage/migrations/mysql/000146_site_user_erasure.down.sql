ALTER TABLE site_users
  DROP CONSTRAINT site_users_erasure_state,
  MODIFY COLUMN username VARBINARY(64) NOT NULL,
  ADD CONSTRAINT site_users_distinct_roles CHECK ((role IS NULL) <> (custom_role IS NULL)),
  DROP COLUMN erased_at;
