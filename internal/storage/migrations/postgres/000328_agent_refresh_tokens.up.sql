-- Every refresh token an agent connection was given. A used one presented
-- again ends the connection.
CREATE TABLE agent_refresh_tokens (
 site_id UUID NOT NULL,
 token_digest BYTEA NOT NULL CHECK (OCTET_LENGTH(token_digest)=32),
 connection_id UUID NOT NULL,
 issued_at TIMESTAMPTZ NOT NULL,
 used_at TIMESTAMPTZ,
 PRIMARY KEY (site_id,token_digest),
 FOREIGN KEY (site_id,connection_id) REFERENCES agent_connections(site_id,connection_id) ON DELETE CASCADE,
 CHECK (used_at IS NULL OR used_at >= issued_at)
);
CREATE INDEX agent_refresh_tokens_connection ON agent_refresh_tokens(site_id,connection_id);
