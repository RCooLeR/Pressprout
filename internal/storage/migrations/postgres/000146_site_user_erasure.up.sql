ALTER TABLE site_users
  ALTER COLUMN username DROP NOT NULL,
  ADD COLUMN erased_at TIMESTAMP(6) WITH TIME ZONE,
  DROP CONSTRAINT site_users_distinct_roles,
  ADD CONSTRAINT site_users_erasure_state CHECK (
    (erased_at IS NULL AND username IS NOT NULL AND username <> '' AND password_verifier <> ''
      AND ((role IS NULL) <> (custom_role IS NULL)))
    OR (erased_at IS NOT NULL AND username IS NULL AND password_verifier = ''
      AND role IS NULL AND custom_role IS NULL AND locale = '' AND object_id IS NULL)
  );
