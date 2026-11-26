CREATE TABLE module_states (
  module_id VARCHAR(48) COLLATE "C" PRIMARY KEY,
  enabled BOOLEAN NOT NULL,
  generation BIGINT NOT NULL DEFAULT 1 CHECK (generation > 0),
  package_version VARCHAR(29) COLLATE "C" NOT NULL DEFAULT '',
  package_digest VARCHAR(64) COLLATE "C" NOT NULL DEFAULT '',
  dependencies TEXT NULL,
  CHECK ((package_version = '' AND package_digest = '') OR
         (package_version <> '' AND CHAR_LENGTH(package_digest) = 64)),
  CHECK (module_id <> 'core.content' OR enabled)
);

INSERT INTO module_states (module_id, enabled)
VALUES ('core.content', TRUE), ('library.resource-tools', TRUE);
