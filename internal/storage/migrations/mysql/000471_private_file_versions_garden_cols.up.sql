ALTER TABLE private_file_versions
    ADD COLUMN garden_id BINARY(16) NULL,
    ADD COLUMN all_gardens BOOLEAN NOT NULL DEFAULT FALSE;
