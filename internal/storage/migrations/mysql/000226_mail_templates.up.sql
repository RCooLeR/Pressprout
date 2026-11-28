CREATE TABLE mail_templates (
site_id BINARY(16) NOT NULL,
notification VARCHAR(64) NOT NULL,
locale VARCHAR(35) NOT NULL,
version BIGINT NOT NULL CHECK (version>0),
subject VARCHAR(200) NOT NULL CHECK (subject<>''),
body TEXT NOT NULL CHECK (body<>'' AND OCTET_LENGTH(body)<=16384),
updated_at DATETIME(6) NOT NULL,
updated_by BINARY(16),
PRIMARY KEY (site_id,notification,locale)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;
