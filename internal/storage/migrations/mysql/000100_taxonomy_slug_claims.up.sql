CREATE TABLE IF NOT EXISTS taxonomy_slug_claims (
site_id BINARY(16) NOT NULL,
locale VARBINARY(35) NOT NULL,
kind VARBINARY(16) NOT NULL,
normalized_slug VARBINARY(512) NOT NULL,
term_id BINARY(16) NOT NULL,
PRIMARY KEY (site_id,locale,kind,normalized_slug),
KEY taxonomy_slug_claims_owner_idx (site_id,locale,term_id,normalized_slug),
FOREIGN KEY (site_id,term_id,kind) REFERENCES taxonomy_terms(site_id,term_id,kind)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;
