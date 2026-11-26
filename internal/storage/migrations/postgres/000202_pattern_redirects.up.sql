CREATE TABLE pattern_redirects (
site_id UUID NOT NULL,
host_id UUID NOT NULL,
locale VARCHAR(35) COLLATE "C" NOT NULL,
source_prefix VARCHAR(512) COLLATE "C" NOT NULL CHECK (OCTET_LENGTH(source_prefix)<=512),
target_prefix VARCHAR(512) COLLATE "C" NOT NULL CHECK (OCTET_LENGTH(target_prefix)<=512),
status INTEGER NOT NULL CHECK (status IN (301,302,307,308)),
version BIGINT NOT NULL CHECK (version>0),
active BOOLEAN NOT NULL,
PRIMARY KEY (site_id,host_id,source_prefix)
);
