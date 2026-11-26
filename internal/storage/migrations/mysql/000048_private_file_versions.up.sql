CREATE TABLE private_file_versions (
site_id BINARY(16) NOT NULL,
version_id BINARY(16) NOT NULL,
file_id BINARY(16) NOT NULL,
checksum CHAR(64) NOT NULL,
byte_length BIGINT NOT NULL CHECK (byte_length>0),
detected_type VARCHAR(128) NOT NULL,
display_name VARCHAR(255) NOT NULL,
created_at DATETIME(6) NOT NULL,
PRIMARY KEY (site_id,version_id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;
