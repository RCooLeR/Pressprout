-- Expand the agent approval inbox to support high-impact site operations
-- and larger JSON argument payloads (up to 64 KiB) across MySQL and MariaDB.
CREATE TABLE agent_requests_next (
 site_id BINARY(16) NOT NULL,
 request_id BINARY(16) NOT NULL,
 connection_id BINARY(16) NOT NULL,
 actor_id BINARY(16) NOT NULL,
 client_name VARCHAR(128) NOT NULL,
 operation VARCHAR(32) NOT NULL,
 content_id BINARY(16) NOT NULL,
 locale VARCHAR(64) NOT NULL,
 arguments MEDIUMTEXT NOT NULL,
 status VARCHAR(16) NOT NULL,
 created_at DATETIME(6) NOT NULL,
 expires_at DATETIME(6) NOT NULL,
 decided_at DATETIME(6),
 decided_by BINARY(16),
 outcome VARCHAR(512),
 PRIMARY KEY (site_id,request_id),
 KEY agent_requests_status (site_id,status,created_at,request_id),
 KEY agent_requests_connection (site_id,connection_id,created_at),
 FOREIGN KEY (site_id,actor_id) REFERENCES site_users(site_id,user_id),
 CONSTRAINT agent_requests_operation_chk CHECK (operation IN (
  'publish','unpublish','schedule','cancelSchedule','trashArticle',
  'purgeCache','saveSiteDesign','createContentType','updateContentTypeSchema'
 )),
 CONSTRAINT agent_requests_arguments_chk CHECK (OCTET_LENGTH(arguments) BETWEEN 2 AND 65536),
 CONSTRAINT agent_requests_status_chk CHECK (status IN ('pending','approved','rejected','failed','expired')),
 CONSTRAINT agent_requests_expiry_chk CHECK (expires_at > created_at),
 CONSTRAINT agent_requests_decision_chk CHECK ((status = 'pending' AND decided_at IS NULL AND decided_by IS NULL) OR (status <> 'pending' AND decided_at IS NOT NULL))
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

INSERT INTO agent_requests_next (
 site_id,request_id,connection_id,actor_id,client_name,operation,content_id,locale,arguments,status,created_at,expires_at,decided_at,decided_by,outcome
)
SELECT
 site_id,request_id,connection_id,actor_id,client_name,operation,content_id,locale,arguments,status,created_at,expires_at,decided_at,decided_by,outcome
FROM agent_requests;

DROP TABLE agent_requests;
RENAME TABLE agent_requests_next TO agent_requests;
