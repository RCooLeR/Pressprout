CREATE TABLE editorial_writing_guides (
site_id UUID NOT NULL,
locale VARCHAR(35) COLLATE "C" NOT NULL,
instructions TEXT NOT NULL CHECK (OCTET_LENGTH(instructions) <= 4096),
version BIGINT NOT NULL CHECK (version > 0),
PRIMARY KEY (site_id,locale)
);
