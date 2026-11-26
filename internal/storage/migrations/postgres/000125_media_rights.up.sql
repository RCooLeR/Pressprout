CREATE TABLE media_rights (
site_id UUID NOT NULL,
version_id UUID NOT NULL,
territory VARCHAR(6) COLLATE "C" NOT NULL,
rights_revision BIGINT NOT NULL CHECK (rights_revision > 0),
is_current BOOLEAN NOT NULL,
creator VARCHAR(255) NOT NULL,
credit VARCHAR(255) NOT NULL,
license VARCHAR(255) NOT NULL,
source VARCHAR(1024) NOT NULL,
use_scope VARCHAR(1024) NOT NULL,
valid_from TIMESTAMPTZ,
expires_at TIMESTAMPTZ,
changed_by UUID NOT NULL,
changed_at TIMESTAMPTZ NOT NULL,
PRIMARY KEY (site_id,version_id,territory,rights_revision),
FOREIGN KEY (site_id,version_id) REFERENCES private_file_versions(site_id,version_id),
FOREIGN KEY (site_id,changed_by) REFERENCES site_users(site_id,user_id),
CHECK (valid_from IS NULL OR expires_at IS NULL OR valid_from < expires_at)
);

CREATE INDEX media_rights_expiry ON media_rights(site_id,is_current,expires_at,version_id,territory);
CREATE INDEX media_rights_territory_expiry ON media_rights(site_id,is_current,territory,expires_at,version_id);
