ALTER TABLE download_grants ADD COLUMN account_id UUID, ADD CONSTRAINT download_grant_account_fk FOREIGN KEY (site_id,account_id) REFERENCES site_users(site_id,user_id);
CREATE INDEX download_grant_account_idx ON download_grants(site_id,account_id) WHERE account_id IS NOT NULL;
