-- require_empty_download_grant_accounts
ALTER TABLE download_grants DROP FOREIGN KEY download_grant_account_fk, DROP COLUMN account_id;
