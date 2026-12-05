-- An agent connection acts for one user with the capabilities granted as
-- scopes, intersected on every call with the user's current role. It lives at
-- most eight hours from approval. Only digests of codes and tokens are kept.
CREATE TABLE agent_connections (
 site_id UUID NOT NULL,
 connection_id UUID NOT NULL,
 actor_id UUID NOT NULL,
 credential_version BIGINT NOT NULL CHECK (credential_version > 0),
 restore_epoch UUID,
 config_digest BYTEA NOT NULL CHECK (OCTET_LENGTH(config_digest)=32),
 config_generation BIGINT NOT NULL CHECK (config_generation > 0),
 client_id VARCHAR(1024) NOT NULL,
 client_name VARCHAR(128) NOT NULL,
 redirect_uri VARCHAR(1024) NOT NULL,
 resource_uri VARCHAR(1024) NOT NULL,
 challenge CHAR(43) NOT NULL,
 capabilities BIGINT NOT NULL CHECK (capabilities BETWEEN 1 AND 8191),
 direct_publication BOOLEAN NOT NULL,
 code_digest BYTEA NOT NULL CHECK (OCTET_LENGTH(code_digest)=32),
 code_expires_at TIMESTAMPTZ NOT NULL,
 code_consumed BOOLEAN NOT NULL,
 access_digest BYTEA CHECK (access_digest IS NULL OR OCTET_LENGTH(access_digest)=32),
 access_expires_at TIMESTAMPTZ,
 approved_at TIMESTAMPTZ NOT NULL,
 expires_at TIMESTAMPTZ NOT NULL,
 last_used_at TIMESTAMPTZ,
 revoked_at TIMESTAMPTZ,
 revoked_reason VARCHAR(32),
 PRIMARY KEY (site_id,connection_id),
 UNIQUE (site_id,code_digest),
 UNIQUE (site_id,access_digest),
 FOREIGN KEY (site_id,actor_id) REFERENCES site_users(site_id,user_id) ON DELETE CASCADE,
 CHECK (code_expires_at > approved_at AND expires_at >= code_expires_at),
 CHECK ((code_consumed AND access_digest IS NOT NULL AND access_expires_at IS NOT NULL) OR (NOT code_consumed AND access_digest IS NULL AND access_expires_at IS NULL)),
 CHECK ((revoked_at IS NULL AND revoked_reason IS NULL) OR (revoked_at IS NOT NULL AND revoked_reason IS NOT NULL))
);
CREATE INDEX agent_connections_actor ON agent_connections(site_id,actor_id,approved_at);
CREATE INDEX agent_connections_expiry ON agent_connections(site_id,expires_at,connection_id);
