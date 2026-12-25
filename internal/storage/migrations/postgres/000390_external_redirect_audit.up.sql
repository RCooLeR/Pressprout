CREATE TABLE external_redirect_audit (
    site_id UUID NOT NULL,
    host_id UUID NOT NULL,
    source_path VARCHAR(512) COLLATE pg_catalog."C" NOT NULL,
    version BIGINT NOT NULL CHECK (version > 0),
    action VARCHAR(16) NOT NULL CHECK (action IN ('set', 'remove')),
    target_url TEXT NOT NULL,
    status INT NOT NULL CHECK (status IN (301, 302, 307, 308)),
    actor_id UUID,
    occurred_at TIMESTAMPTZ NOT NULL,
    PRIMARY KEY (site_id, host_id, source_path, version)
);
