-- The approval inbox: publication, scheduling and trashing asked for by an
-- agent connection without direct execution. A request outlives its
-- connection so its decision stays readable.
CREATE TABLE agent_requests (
 site_id UUID NOT NULL,
 request_id UUID NOT NULL,
 connection_id UUID NOT NULL,
 actor_id UUID NOT NULL,
 client_name VARCHAR(128) NOT NULL,
 operation VARCHAR(32) COLLATE "C" NOT NULL CHECK (operation IN ('publish','unpublish','schedule','cancelSchedule','trashArticle')),
 content_id UUID NOT NULL,
 locale VARCHAR(64) COLLATE "C" NOT NULL,
 arguments TEXT NOT NULL CHECK (OCTET_LENGTH(arguments) BETWEEN 2 AND 4096),
 status VARCHAR(16) COLLATE "C" NOT NULL CHECK (status IN ('pending','approved','rejected','failed','expired')),
 created_at TIMESTAMPTZ NOT NULL,
 expires_at TIMESTAMPTZ NOT NULL,
 decided_at TIMESTAMPTZ,
 decided_by UUID,
 outcome VARCHAR(512),
 PRIMARY KEY (site_id,request_id),
 FOREIGN KEY (site_id,actor_id) REFERENCES site_users(site_id,user_id),
 CHECK (expires_at > created_at),
 CHECK ((status = 'pending' AND decided_at IS NULL AND decided_by IS NULL) OR (status <> 'pending' AND decided_at IS NOT NULL))
);
CREATE INDEX agent_requests_status ON agent_requests(site_id,status,created_at,request_id);
CREATE INDEX agent_requests_connection ON agent_requests(site_id,connection_id,created_at);
