ALTER TABLE site_users
    ADD COLUMN object_id UUID,
    DROP CONSTRAINT site_users_erasure_state,
    ADD CONSTRAINT site_users_erasure_state CHECK (
        (erased_at IS NULL AND username IS NOT NULL AND username <> '' AND password_verifier <> ''
          AND ((role IS NULL) <> (custom_role IS NULL)))
        OR (erased_at IS NOT NULL AND username IS NULL AND password_verifier = ''
          AND role IS NULL AND custom_role IS NULL AND locale = '' AND object_id IS NULL)
    );
