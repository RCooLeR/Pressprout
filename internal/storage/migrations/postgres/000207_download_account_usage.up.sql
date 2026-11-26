CREATE TABLE download_account_usage (
    site_id UUID NOT NULL,
    package_id UUID NOT NULL,
    account_id UUID NOT NULL,
    downloads_used BIGINT NOT NULL DEFAULT 0 CHECK (downloads_used>=0),
    PRIMARY KEY (site_id,package_id,account_id),
    FOREIGN KEY (site_id,package_id) REFERENCES download_packages(site_id,package_id),
    FOREIGN KEY (site_id,account_id) REFERENCES site_users(site_id,user_id)
);
CREATE INDEX download_account_usage_account_idx ON download_account_usage(site_id,account_id);
