CREATE TABLE IF NOT EXISTS taxonomy_slug_claims (
site_id UUID NOT NULL,
locale VARCHAR(35) COLLATE "C" NOT NULL,
kind VARCHAR(16) COLLATE "C" NOT NULL,
normalized_slug VARCHAR(512) COLLATE "C" NOT NULL,
term_id UUID NOT NULL,
PRIMARY KEY (site_id,locale,kind,normalized_slug),
FOREIGN KEY (site_id,term_id,kind) REFERENCES taxonomy_terms(site_id,term_id,kind)
);
CREATE INDEX IF NOT EXISTS taxonomy_slug_claims_owner_idx ON taxonomy_slug_claims(site_id,locale,term_id,normalized_slug);
