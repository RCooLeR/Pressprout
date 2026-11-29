CREATE TABLE site_mail_settings (
site_id BINARY(16) PRIMARY KEY,
version BIGINT NOT NULL CHECK (version>0),
notification_sender VARCHAR(254) NOT NULL,
desk_origin VARCHAR(255) NOT NULL,
locale VARCHAR(35) NOT NULL CHECK (locale<>''),
updated_at DATETIME(6) NOT NULL,
updated_by BINARY(16)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;
