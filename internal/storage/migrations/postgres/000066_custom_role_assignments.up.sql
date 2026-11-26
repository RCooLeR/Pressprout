CREATE INDEX site_users_custom_role_idx ON site_users(site_id,custom_role);
ALTER TABLE site_users ADD CONSTRAINT site_users_custom_role_fk FOREIGN KEY (site_id,custom_role) REFERENCES site_roles(site_id,role_id);
