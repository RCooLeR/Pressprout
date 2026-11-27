CREATE TABLE site_user_totp (
    site_id UUID NOT NULL,
    user_id UUID NOT NULL,
    sealed_seed BYTEA NOT NULL CHECK (OCTET_LENGTH(sealed_seed) BETWEEN 1 AND 512),
    last_counter BIGINT NOT NULL CHECK (last_counter >= 0),
    PRIMARY KEY (site_id,user_id),
    FOREIGN KEY (site_id,user_id) REFERENCES site_users(site_id,user_id) ON DELETE CASCADE
);
