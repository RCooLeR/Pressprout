CREATE TABLE agent_requests_prev (
 site_id BINARY(16) NOT NULL,
 request_id BINARY(16) NOT NULL,
 connection_id BINARY(16) NOT NULL,
 actor_id BINARY(16) NOT NULL,
 client_name VARCHAR(128) NOT NULL,
 operation VARCHAR(32) NOT NULL CHECK (operation IN ('publish','unpublish','schedule','cancelSchedule','trashArticle')),
 content_id BINARY(16) NOT NULL,
 locale VARCHAR(64) NOT NULL,
 arguments TEXT NOT NULL CHECK (OCTET_LENGTH(arguments) BETWEEN 2 AND 4096),
 status VARCHAR(16) NOT NULL CHECK (status IN ('pending','approved','rejected','failed','expired')),
 created_at DATETIME(6) NOT NULL,
 expires_at DATETIME(6) NOT NULL,
 decided_at DATETIME(6),
 decided_by BINARY(16),
 outcome VARCHAR(512),
 PRIMARY KEY (site_id,request_id),
 KEY agent_requests_status (site_id,status,created_at,request_id),
 KEY agent_requests_connection (site_id,connection_id,created_at),
 FOREIGN KEY (site_id,actor_id) REFERENCES site_users(site_id,user_id),
 CHECK (expires_at > created_at),
 CHECK ((status = 'pending' AND decided_at IS NULL AND decided_by IS NULL) OR (status <> 'pending' AND decided_at IS NOT NULL))
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

INSERT INTO agent_requests_prev (
 site_id,request_id,connection_id,actor_id,client_name,operation,content_id,locale,arguments,status,created_at,expires_at,decided_at,decided_by,outcome
)
SELECT
 site_id,request_id,connection_id,actor_id,client_name,operation,content_id,locale,arguments,status,created_at,expires_at,decided_at,decided_by,outcome
FROM agent_requests
WHERE operation IN ('publish','unpublish','schedule','cancelSchedule','trashArticle') AND OCTET_LENGTH(arguments) <= 4096;

DROP TABLE agent_requests;
RENAME TABLE agent_requests_prev TO agent_requests;
