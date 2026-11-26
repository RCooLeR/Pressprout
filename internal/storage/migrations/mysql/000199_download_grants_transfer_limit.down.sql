-- require_no_download_grants_transfer_limits
ALTER TABLE download_grants DROP COLUMN download_limit, DROP COLUMN downloads_used;
