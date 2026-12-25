ALTER TABLE site_users
    DROP CONSTRAINT site_users_erasure_state,
    DROP CONSTRAINT site_users_role_check,
    DROP CONSTRAINT site_users_custom_role_fk,
    ADD CONSTRAINT site_users_erasure_state CHECK (
        ((erased_at IS NULL) AND (username IS NOT NULL) AND ((username)::text <> ''::text) AND ((password_verifier)::text <> ''::text))
        OR ((erased_at IS NOT NULL) AND (username IS NULL) AND ((password_verifier)::text = ''::text))
    );
