CREATE TABLE site_user_totp (
    site_id BINARY(16) NOT NULL,
    user_id BINARY(16) NOT NULL,
    sealed_seed VARBINARY(512) NOT NULL CHECK (OCTET_LENGTH(sealed_seed) > 0),
    last_counter BIGINT NOT NULL CHECK (last_counter >= 0),
    PRIMARY KEY (site_id,user_id),
    FOREIGN KEY (site_id,user_id) REFERENCES site_users(site_id,user_id) ON DELETE CASCADE
) ENGINE=InnoDB;
