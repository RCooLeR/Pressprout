UPDATE site_users SET role = NULL, custom_role = NULL, locale = '' WHERE erased_at IS NULL;
