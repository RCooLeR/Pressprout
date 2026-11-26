CREATE TABLE site_roles (
site_id UUID NOT NULL,
role_id VARCHAR(48) COLLATE "C" NOT NULL,
label VARCHAR(128) NOT NULL,
capabilities SMALLINT NOT NULL CHECK (capabilities BETWEEN 0 AND 15 AND (capabilities=0 OR MOD(capabilities,2)=1)),
version BIGINT NOT NULL CHECK (version > 0),
PRIMARY KEY (site_id,role_id)
);
