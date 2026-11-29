CREATE TABLE site_user_devices (
site_id BINARY(16) NOT NULL,
user_id BINARY(16) NOT NULL,
device_digest BINARY(32) NOT NULL,
first_seen_at DATETIME(6) NOT NULL,
last_seen_at DATETIME(6) NOT NULL,
PRIMARY KEY (site_id,user_id,device_digest),
KEY site_user_devices_seen (site_id,last_seen_at),
CONSTRAINT site_user_devices_account FOREIGN KEY (site_id,user_id) REFERENCES site_users(site_id,user_id) ON DELETE CASCADE
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;
