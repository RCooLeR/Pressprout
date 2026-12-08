-- A preview grant is held by a desk session or, for a draft preview link an agent asked for, by an
-- agent connection: exactly one of the two. The bearer digest alone now identifies a grant.
ALTER TABLE preview_grants
    DROP CONSTRAINT preview_grants_pkey,
    DROP CONSTRAINT preview_grants_site_id_token_digest_key,
    ALTER COLUMN session_digest DROP NOT NULL,
    ADD COLUMN agent_connection_id UUID,
    ADD CONSTRAINT preview_grants_pkey PRIMARY KEY (site_id, token_digest),
    ADD CONSTRAINT preview_grants_holder_check CHECK ((session_digest IS NULL) <> (agent_connection_id IS NULL)),
    ADD CONSTRAINT preview_grants_agent_fkey FOREIGN KEY (site_id, agent_connection_id) REFERENCES agent_connections(site_id, connection_id) ON DELETE CASCADE;
CREATE INDEX preview_grants_session_idx ON preview_grants (site_id, session_digest);
CREATE INDEX preview_grants_agent_idx ON preview_grants (site_id, agent_connection_id);
