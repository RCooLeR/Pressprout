ALTER TABLE site_users ADD INDEX site_users_custom_role_idx (site_id,custom_role),
ADD CONSTRAINT site_users_custom_role_fk FOREIGN KEY (site_id,custom_role) REFERENCES site_roles(site_id,role_id);
