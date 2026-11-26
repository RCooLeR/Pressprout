CREATE TABLE theme_activations (
site_id UUID NOT NULL,
generation BIGINT NOT NULL CHECK (generation > 0),
theme_id VARCHAR(128) COLLATE "C" NOT NULL,
theme_version VARCHAR(128) COLLATE "C" NOT NULL,
release_digest VARCHAR(64) COLLATE "C" NOT NULL,
PRIMARY KEY (site_id, generation)
);
