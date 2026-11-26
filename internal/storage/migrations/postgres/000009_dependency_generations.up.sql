CREATE TABLE dependency_generations (
site_id UUID NOT NULL,
scope VARCHAR(64) COLLATE "C" NOT NULL,
scope_key VARCHAR(128) COLLATE "C" NOT NULL,
generation BIGINT NOT NULL CHECK (generation > 0),
PRIMARY KEY (site_id, scope, scope_key)
);

