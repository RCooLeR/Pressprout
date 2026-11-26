CREATE TABLE taxonomy_localizations (
site_id UUID NOT NULL,
term_id UUID NOT NULL,
kind VARCHAR(16) COLLATE "C" NOT NULL,
locale VARCHAR(35) COLLATE "C" NOT NULL,
label VARCHAR(255) NOT NULL,
normalized_slug VARCHAR(512) COLLATE "C" NOT NULL,
PRIMARY KEY (site_id,locale,term_id),
UNIQUE (site_id,locale,kind,normalized_slug),
FOREIGN KEY (site_id,term_id,kind) REFERENCES taxonomy_terms(site_id,term_id,kind)
);
