CREATE TABLE agent_dcr_clients (
 site_id UUID NOT NULL,
 client_id VARCHAR(64) COLLATE "C" NOT NULL,
 client_name VARCHAR(128) NOT NULL,
 redirect_uris TEXT NOT NULL,
 created_at TIMESTAMPTZ NOT NULL,
 expires_at TIMESTAMPTZ NOT NULL,
 PRIMARY KEY (site_id, client_id),
 CHECK (expires_at > created_at)
);
CREATE INDEX agent_dcr_clients_expires ON agent_dcr_clients(site_id, expires_at);
