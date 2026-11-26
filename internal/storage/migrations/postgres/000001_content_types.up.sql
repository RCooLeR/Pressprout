CREATE TABLE content_types (
type_id UUID PRIMARY KEY,
site_id UUID NOT NULL,
namespace VARCHAR(64) COLLATE "C" NOT NULL,
api_key VARCHAR(64) COLLATE "C" NOT NULL,
label VARCHAR(255) NOT NULL,
active_schema_version BIGINT NOT NULL CHECK (active_schema_version > 0),
provisioning_state VARCHAR(16) NOT NULL CHECK (provisioning_state IN ('pending','active','failed')),
UNIQUE (site_id, namespace, api_key),
UNIQUE (type_id, site_id)
);

