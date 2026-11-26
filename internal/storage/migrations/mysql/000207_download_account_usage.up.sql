CREATE TABLE download_account_usage (
    site_id BINARY(16) NOT NULL,
    package_id BINARY(16) NOT NULL,
    account_id BINARY(16) NOT NULL,
    downloads_used BIGINT NOT NULL DEFAULT 0 CHECK (downloads_used>=0),
    PRIMARY KEY (site_id,package_id,account_id),
    FOREIGN KEY (site_id,package_id) REFERENCES download_packages(site_id,package_id),
    FOREIGN KEY (site_id,account_id) REFERENCES site_users(site_id,user_id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;
