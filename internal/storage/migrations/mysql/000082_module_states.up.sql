CREATE TABLE module_states (
  module_id VARCHAR(48) CHARACTER SET ascii COLLATE ascii_bin PRIMARY KEY,
  enabled BOOLEAN NOT NULL CHECK (enabled IN (0,1)),
  generation BIGINT NOT NULL DEFAULT 1 CHECK (generation > 0),
  package_version VARCHAR(29) CHARACTER SET ascii COLLATE ascii_bin NOT NULL DEFAULT '',
  package_digest VARCHAR(64) CHARACTER SET ascii COLLATE ascii_bin NOT NULL DEFAULT '',
  dependencies TEXT NULL,
  CHECK ((package_version = '' AND package_digest = '') OR
         (package_version <> '' AND CHAR_LENGTH(package_digest) = 64)),
  CHECK (module_id <> 'core.content' OR enabled)
) ENGINE=InnoDB
AS SELECT 'core.content' AS module_id, TRUE AS enabled, 1 AS generation
UNION ALL SELECT 'library.resource-tools', TRUE, 1;
