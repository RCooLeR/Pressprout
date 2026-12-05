-- Grants cover a whole site or one language. Refuse the upgrade while a grant
-- still names one article.
DO $$
BEGIN
    LOCK TABLE site_users IN SHARE MODE;
    IF EXISTS (SELECT 1 FROM site_users WHERE object_id IS NOT NULL) THEN
        RAISE EXCEPTION 'change article grants to site or language grants before upgrading';
    END IF;
    ALTER TABLE site_users
        DROP CONSTRAINT site_users_erasure_state,
        DROP COLUMN object_id,
        ADD CONSTRAINT site_users_erasure_state CHECK (
            (erased_at IS NULL AND username IS NOT NULL AND username <> '' AND password_verifier <> ''
              AND ((role IS NULL) <> (custom_role IS NULL)))
            OR (erased_at IS NOT NULL AND username IS NULL AND password_verifier = ''
              AND role IS NULL AND custom_role IS NULL AND locale = '')
        );
END $$;
