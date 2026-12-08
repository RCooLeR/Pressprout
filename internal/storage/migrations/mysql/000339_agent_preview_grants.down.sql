-- forget_agent_previews
ALTER TABLE preview_grants
    DROP FOREIGN KEY preview_grants_agent_fkey,
    DROP CONSTRAINT preview_grants_holder_check,
    DROP PRIMARY KEY,
    DROP KEY preview_grants_agent_idx,
    DROP KEY preview_grants_session_idx,
    DROP COLUMN agent_connection_id,
    MODIFY session_digest binary(32) NOT NULL,
    ADD PRIMARY KEY (site_id, session_digest, token_digest),
    ADD UNIQUE KEY site_id (site_id, token_digest);
