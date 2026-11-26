CREATE TABLE dependency_generations (
site_id BINARY(16) NOT NULL,
scope VARBINARY(64) NOT NULL,
scope_key VARBINARY(128) NOT NULL,
generation BIGINT NOT NULL CHECK (generation > 0),
PRIMARY KEY (site_id, scope, scope_key)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

