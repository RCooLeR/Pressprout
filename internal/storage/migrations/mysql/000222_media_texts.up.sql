CREATE TABLE media_texts (
site_id BINARY(16) NOT NULL,
version_id BINARY(16) NOT NULL,
locale VARCHAR(35) COLLATE utf8mb4_bin NOT NULL,
alt TEXT NOT NULL CHECK (OCTET_LENGTH(alt)<=2048),
caption TEXT NOT NULL CHECK (OCTET_LENGTH(caption)<=8192),
revision BIGINT NOT NULL CHECK (revision>0),
PRIMARY KEY (site_id,version_id,locale),
FOREIGN KEY (site_id,version_id) REFERENCES private_file_versions(site_id,version_id) ON DELETE CASCADE
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;
