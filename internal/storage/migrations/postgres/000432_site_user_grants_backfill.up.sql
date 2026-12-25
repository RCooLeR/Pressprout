INSERT INTO site_user_grants (site_id, user_id, ordinal, role, custom_role, all_gardens, all_locales, all_types, ends_at)
SELECT site_id, user_id, 0, role, custom_role, TRUE, (locale = ''), TRUE, NULL
FROM site_users
WHERE erased_at IS NULL AND (role IS NOT NULL OR custom_role IS NOT NULL);
