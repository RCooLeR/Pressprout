ALTER TABLE site_user_grants
    ADD CONSTRAINT site_user_grants_garden_admin_scoped CHECK (role IS NULL OR role <> 'garden_admin' OR NOT all_gardens);
