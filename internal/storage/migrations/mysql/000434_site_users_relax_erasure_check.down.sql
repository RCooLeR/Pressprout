ALTER TABLE site_users
    DROP CHECK site_users_erasure_state,
    ADD CONSTRAINT site_users_builtin_roles CHECK ((role IN ('admin', 'editor', 'translator', 'publisher'))),
    ADD CONSTRAINT site_users_custom_role_fk FOREIGN KEY (site_id, custom_role) REFERENCES site_roles (site_id, role_id),
    ADD CONSTRAINT site_users_erasure_state CHECK (
        (((erased_at IS NULL) AND (username IS NOT NULL) AND (username <> '') AND (password_verifier <> '') AND ((role IS NULL) <> (custom_role IS NULL)))
        OR ((erased_at IS NOT NULL) AND (username IS NULL) AND (password_verifier = '') AND (role IS NULL) AND (custom_role IS NULL) AND (locale = '')))
    );
