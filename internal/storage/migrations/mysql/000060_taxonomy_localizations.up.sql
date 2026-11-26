CREATE TABLE taxonomy_localizations (
site_id BINARY(16) NOT NULL,
term_id BINARY(16) NOT NULL,
kind VARBINARY(16) NOT NULL,
locale VARBINARY(35) NOT NULL,
label VARCHAR(255) NOT NULL,
normalized_slug VARBINARY(512) NOT NULL,
PRIMARY KEY (site_id,locale,term_id),
UNIQUE (site_id,locale,kind,normalized_slug),
FOREIGN KEY (site_id,term_id,kind) REFERENCES taxonomy_terms(site_id,term_id,kind)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;
