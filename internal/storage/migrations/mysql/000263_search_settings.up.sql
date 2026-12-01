CREATE TABLE search_settings (
site_id BINARY(16) NOT NULL,
host_id BINARY(16) NOT NULL,
version BIGINT NOT NULL CHECK (version > 0),
mode VARCHAR(16) NOT NULL CHECK (mode IN ('runtime','keyword','hybrid')),
profile_id VARCHAR(64) NOT NULL,
PRIMARY KEY(site_id,host_id),
CHECK ((mode='hybrid' AND OCTET_LENGTH(profile_id)=64) OR (mode IN ('runtime','keyword') AND OCTET_LENGTH(profile_id)=0))
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;
