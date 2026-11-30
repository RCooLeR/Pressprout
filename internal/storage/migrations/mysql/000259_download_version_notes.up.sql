-- Changelog notes per bound version, shown to recipients. notes_revision orders edits (If-Match).
ALTER TABLE download_package_files ADD COLUMN notes VARCHAR(4096) NOT NULL DEFAULT '' CHECK (OCTET_LENGTH(notes)<=4096),
    ADD COLUMN notes_revision BIGINT NOT NULL DEFAULT 0 CHECK (notes_revision>=0);
