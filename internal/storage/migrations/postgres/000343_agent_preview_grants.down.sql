-- Agent preview links are bearer grants of ten minutes at most; downgrading ends them.
DO $$
BEGIN
    LOCK TABLE preview_grants IN EXCLUSIVE MODE;
    DELETE FROM preview_grants WHERE agent_connection_id IS NOT NULL;
    DROP INDEX preview_grants_agent_idx;
    DROP INDEX preview_grants_session_idx;
    ALTER TABLE preview_grants
        DROP CONSTRAINT preview_grants_pkey,
        DROP COLUMN agent_connection_id,
        ALTER COLUMN session_digest SET NOT NULL,
        ADD CONSTRAINT preview_grants_pkey PRIMARY KEY (site_id, session_digest, token_digest),
        ADD CONSTRAINT preview_grants_site_id_token_digest_key UNIQUE (site_id, token_digest);
END $$;
