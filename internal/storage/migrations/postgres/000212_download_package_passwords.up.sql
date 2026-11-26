CREATE TABLE download_package_passwords (
    site_id UUID NOT NULL,
    package_id UUID NOT NULL,
    version BIGINT NOT NULL CHECK (version>0),
    verifier VARCHAR(255),
    signing_key BYTEA,
    PRIMARY KEY (site_id,package_id),
    FOREIGN KEY (site_id,package_id) REFERENCES download_packages(site_id,package_id),
    CHECK ((verifier IS NULL AND signing_key IS NULL)
        OR (verifier IS NOT NULL AND signing_key IS NOT NULL AND OCTET_LENGTH(signing_key)=32))
);
