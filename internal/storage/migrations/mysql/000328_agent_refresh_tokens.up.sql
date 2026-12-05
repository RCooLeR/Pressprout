-- Every refresh token an agent connection was given. A used one presented
-- again ends the connection.
CREATE TABLE agent_refresh_tokens (
 site_id BINARY(16) NOT NULL,
 token_digest BINARY(32) NOT NULL,
 connection_id BINARY(16) NOT NULL,
 issued_at DATETIME(6) NOT NULL,
 used_at DATETIME(6),
 PRIMARY KEY (site_id,token_digest),
 KEY agent_refresh_tokens_connection (site_id,connection_id),
 FOREIGN KEY (site_id,connection_id) REFERENCES agent_connections(site_id,connection_id) ON DELETE CASCADE,
 CHECK (used_at IS NULL OR used_at >= issued_at)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;
