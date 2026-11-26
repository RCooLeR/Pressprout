CREATE TABLE reading_site_profiles (
site_id UUID NOT NULL,
host_id UUID NOT NULL,
locale VARCHAR(35) COLLATE "C" NOT NULL,
site_title VARCHAR(120) NOT NULL,
tagline VARCHAR(280) NOT NULL,
PRIMARY KEY (site_id,host_id,locale),
FOREIGN KEY (site_id,host_id) REFERENCES reading_settings(site_id,host_id) ON DELETE CASCADE,
CHECK (OCTET_LENGTH(site_title)>0 OR OCTET_LENGTH(tagline)>0)
);
