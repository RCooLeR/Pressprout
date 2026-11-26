ALTER TABLE download_packages ADD COLUMN account_download_limit BIGINT NOT NULL DEFAULT 0 CHECK (account_download_limit>=0);
