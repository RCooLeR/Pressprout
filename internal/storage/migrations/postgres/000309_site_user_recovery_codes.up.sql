CREATE TABLE site_user_recovery_codes (
    site_id UUID NOT NULL,
    user_id UUID NOT NULL,
    code_digest BYTEA NOT NULL CHECK (OCTET_LENGTH(code_digest) = 32),
    PRIMARY KEY (site_id,user_id,code_digest),
    FOREIGN KEY (site_id,user_id) REFERENCES site_user_totp(site_id,user_id) ON DELETE CASCADE
);
