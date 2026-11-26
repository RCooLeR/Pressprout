CREATE TABLE pattern_redirects (
site_id BINARY(16) NOT NULL,
host_id BINARY(16) NOT NULL,
locale VARBINARY(35) NOT NULL,
source_prefix VARBINARY(512) NOT NULL,
target_prefix VARBINARY(512) NOT NULL,
status INTEGER NOT NULL CHECK (status IN (301,302,307,308)),
version BIGINT NOT NULL CHECK (version>0),
active BOOLEAN NOT NULL CHECK (active IN (0,1)),
PRIMARY KEY (site_id,host_id,source_prefix)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;
