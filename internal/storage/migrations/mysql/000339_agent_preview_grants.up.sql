-- A preview grant is held by a desk session or, for a draft preview link an agent asked for, by an
-- agent connection: exactly one of the two. The bearer digest alone now identifies a grant.
ALTER TABLE preview_grants
    DROP PRIMARY KEY,
    DROP KEY site_id,
    MODIFY session_digest binary(32) NULL,
    ADD COLUMN agent_connection_id binary(16) NULL AFTER session_digest,
    ADD PRIMARY KEY (site_id, token_digest),
    ADD KEY preview_grants_session_idx (site_id, session_digest),
    ADD KEY preview_grants_agent_idx (site_id, agent_connection_id),
    ADD CONSTRAINT preview_grants_holder_check CHECK ((session_digest IS NULL) <> (agent_connection_id IS NULL)),
    ADD CONSTRAINT preview_grants_agent_fkey FOREIGN KEY (site_id, agent_connection_id) REFERENCES agent_connections (site_id, connection_id) ON DELETE CASCADE;
