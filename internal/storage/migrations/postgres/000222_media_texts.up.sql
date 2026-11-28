CREATE TABLE media_texts (
site_id UUID NOT NULL,
version_id UUID NOT NULL,
locale VARCHAR(35) COLLATE "C" NOT NULL,
alt TEXT NOT NULL CHECK (octet_length(alt)<=2048),
caption TEXT NOT NULL CHECK (octet_length(caption)<=8192),
revision BIGINT NOT NULL CHECK (revision>0),
PRIMARY KEY (site_id,version_id,locale),
FOREIGN KEY (site_id,version_id) REFERENCES private_file_versions(site_id,version_id) ON DELETE CASCADE
);
