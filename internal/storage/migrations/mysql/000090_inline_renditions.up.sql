CREATE TABLE IF NOT EXISTS public_inline_media (
site_id BINARY(16) NOT NULL,
version_id BINARY(16) NOT NULL,
checksum CHAR(64) NOT NULL,
byte_length BIGINT NOT NULL CHECK (byte_length>0),
width INTEGER NOT NULL CHECK (width>0),
height INTEGER NOT NULL CHECK (height>0),
PRIMARY KEY (site_id,version_id),
FOREIGN KEY (site_id,version_id) REFERENCES private_file_versions(site_id,version_id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;
