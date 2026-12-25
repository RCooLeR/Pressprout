INSERT INTO site_user_grant_locales (site_id, user_id, ordinal, locale)
SELECT site_id, user_id, 0, locale
FROM site_users
WHERE erased_at IS NULL AND locale <> '' AND (role IS NOT NULL OR custom_role IS NOT NULL);
