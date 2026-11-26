CREATE TABLE site_roles (
site_id BINARY(16) NOT NULL,
role_id VARBINARY(48) NOT NULL,
label VARCHAR(128) NOT NULL,
capabilities SMALLINT NOT NULL CHECK (capabilities BETWEEN 0 AND 15 AND (capabilities=0 OR MOD(capabilities,2)=1)),
version BIGINT NOT NULL CHECK (version > 0),
PRIMARY KEY (site_id,role_id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;
