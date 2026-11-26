CREATE TABLE taxonomy_terms (
site_id BINARY(16) NOT NULL,
term_id BINARY(16) NOT NULL,
kind VARBINARY(16) NOT NULL CHECK (kind IN ('category','tag')),
PRIMARY KEY (site_id,term_id),
UNIQUE (site_id,term_id,kind)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;
