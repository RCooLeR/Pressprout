CREATE TABLE theme_activations (
site_id BINARY(16) NOT NULL,
generation BIGINT NOT NULL CHECK (generation > 0),
theme_id VARCHAR(128) NOT NULL,
theme_version VARCHAR(128) NOT NULL,
release_digest VARCHAR(64) NOT NULL,
PRIMARY KEY (site_id, generation)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;
