CREATE TABLE pattern_redirect_withdrawals (
site_id UUID NOT NULL,
host_id UUID NOT NULL,
normalized_path VARCHAR(512) COLLATE "C" NOT NULL CHECK (OCTET_LENGTH(normalized_path)<=512),
PRIMARY KEY (site_id,host_id,normalized_path)
);
