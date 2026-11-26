ALTER TABLE download_packages ADD COLUMN terms_version BIGINT NOT NULL DEFAULT 0 CHECK (terms_version>=0),
    ADD COLUMN terms_required BOOLEAN NOT NULL DEFAULT FALSE;
