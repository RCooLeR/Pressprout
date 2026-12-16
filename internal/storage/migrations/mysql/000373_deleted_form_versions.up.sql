CREATE TABLE deleted_form_versions (
    site_id BINARY(16) NOT NULL,
    form_key VARBINARY(63) NOT NULL,
    version BIGINT NOT NULL CHECK (version > 0),
    PRIMARY KEY (site_id, form_key)
) ENGINE=InnoDB;
