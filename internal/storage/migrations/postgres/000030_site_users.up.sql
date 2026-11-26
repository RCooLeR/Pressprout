CREATE TABLE site_users (
site_id UUID NOT NULL,
user_id UUID NOT NULL,
username VARCHAR(64) COLLATE "C" NOT NULL,
password_verifier VARCHAR(128) NOT NULL,
credential_version BIGINT NOT NULL DEFAULT 1 CHECK (credential_version > 0),
role VARCHAR(16) COLLATE "C" NOT NULL CHECK (role IN ('admin','editor','translator','publisher')),
locale VARCHAR(64) COLLATE "C" NOT NULL,
object_id UUID,
PRIMARY KEY (site_id, user_id),
UNIQUE (site_id, username)
);
