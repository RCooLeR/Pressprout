CREATE TABLE site_user_devices (
site_id UUID NOT NULL,
user_id UUID NOT NULL,
device_digest BYTEA NOT NULL CHECK (octet_length(device_digest)=32),
first_seen_at TIMESTAMPTZ NOT NULL,
last_seen_at TIMESTAMPTZ NOT NULL,
PRIMARY KEY (site_id,user_id,device_digest),
FOREIGN KEY (site_id,user_id) REFERENCES site_users(site_id,user_id) ON DELETE CASCADE
);
CREATE INDEX site_user_devices_seen ON site_user_devices(site_id,last_seen_at);
