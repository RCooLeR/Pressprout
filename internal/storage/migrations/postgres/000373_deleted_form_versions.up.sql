CREATE TABLE deleted_form_versions (
    site_id UUID NOT NULL,
    form_key VARCHAR(63) COLLATE "C" NOT NULL,
    version BIGINT NOT NULL CHECK (version > 0),
    PRIMARY KEY (site_id, form_key)
);
