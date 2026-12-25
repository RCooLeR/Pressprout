-- require_single_legacy_grant
UPDATE site_users
JOIN site_user_grants ON site_user_grants.site_id = site_users.site_id AND site_user_grants.user_id = site_users.user_id AND site_user_grants.ordinal = 0
LEFT JOIN site_user_grant_locales ON site_user_grant_locales.site_id = site_user_grants.site_id AND site_user_grant_locales.user_id = site_user_grants.user_id AND site_user_grant_locales.ordinal = 0
SET site_users.role = site_user_grants.role, site_users.custom_role = site_user_grants.custom_role, site_users.locale = COALESCE(site_user_grant_locales.locale, '')
WHERE site_users.erased_at IS NULL;
