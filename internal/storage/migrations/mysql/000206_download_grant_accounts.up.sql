ALTER TABLE download_grants ADD COLUMN account_id BINARY(16), ADD CONSTRAINT download_grant_account_fk FOREIGN KEY (site_id,account_id) REFERENCES site_users(site_id,user_id);
