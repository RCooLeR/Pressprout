CREATE TABLE agent_dcr_clients (
 site_id BINARY(16) NOT NULL,
 client_id VARCHAR(64) NOT NULL,
 client_name VARCHAR(128) NOT NULL,
 redirect_uris TEXT NOT NULL,
 created_at DATETIME(6) NOT NULL,
 expires_at DATETIME(6) NOT NULL,
 PRIMARY KEY (site_id, client_id),
 KEY agent_dcr_clients_expires (site_id, expires_at),
 CONSTRAINT agent_dcr_clients_expiry_chk CHECK (expires_at > created_at)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;
