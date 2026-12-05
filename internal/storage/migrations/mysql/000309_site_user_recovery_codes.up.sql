CREATE TABLE site_user_recovery_codes (
    site_id BINARY(16) NOT NULL,
    user_id BINARY(16) NOT NULL,
    code_digest BINARY(32) NOT NULL,
    PRIMARY KEY (site_id,user_id,code_digest),
    FOREIGN KEY (site_id,user_id) REFERENCES site_user_totp(site_id,user_id) ON DELETE CASCADE
) ENGINE=InnoDB;
