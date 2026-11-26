CREATE TABLE content_types (
type_id BINARY(16) PRIMARY KEY,
site_id BINARY(16) NOT NULL,
namespace VARBINARY(64) NOT NULL,
api_key VARBINARY(64) NOT NULL,
label VARCHAR(255) NOT NULL,
active_schema_version BIGINT NOT NULL CHECK (active_schema_version > 0),
provisioning_state VARCHAR(16) NOT NULL CHECK (provisioning_state IN ('pending','active','failed')),
UNIQUE (site_id, namespace, api_key),
UNIQUE (type_id, site_id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

