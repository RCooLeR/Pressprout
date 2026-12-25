CREATE TABLE external_redirects (
    site_id UUID NOT NULL,
    host_id UUID NOT NULL,
    source_path VARCHAR(512) COLLATE pg_catalog."C" NOT NULL,
    is_prefix BOOLEAN NOT NULL DEFAULT FALSE,
    target_url TEXT NOT NULL,
    status INT NOT NULL CHECK (status IN (301, 302, 307, 308)),
    version BIGINT NOT NULL CHECK (version > 0),
    active BOOLEAN NOT NULL DEFAULT TRUE,
    updated_at TIMESTAMPTZ NOT NULL,
    updated_by UUID,
    PRIMARY KEY (site_id, host_id, source_path),
    CONSTRAINT external_redirects_source_path_check CHECK (octet_length(source_path) <= 512),
    CONSTRAINT external_redirects_target_url_check CHECK (octet_length(target_url) <= 2048)
);
