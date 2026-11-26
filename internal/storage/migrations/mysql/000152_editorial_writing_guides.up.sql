CREATE TABLE editorial_writing_guides (
site_id BINARY(16) NOT NULL,
locale VARBINARY(35) NOT NULL,
instructions TEXT NOT NULL CHECK (OCTET_LENGTH(instructions) <= 4096),
version BIGINT NOT NULL CHECK (version > 0),
PRIMARY KEY (site_id,locale)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;
