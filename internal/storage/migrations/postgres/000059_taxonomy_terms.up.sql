CREATE TABLE taxonomy_terms (
site_id UUID NOT NULL,
term_id UUID NOT NULL,
kind VARCHAR(16) COLLATE "C" NOT NULL CHECK (kind IN ('category','tag')),
PRIMARY KEY (site_id,term_id),
UNIQUE (site_id,term_id,kind)
);
