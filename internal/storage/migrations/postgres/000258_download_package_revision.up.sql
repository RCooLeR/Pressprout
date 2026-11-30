-- Label, limits and expiry become editable, and the revision orders those edits (If-Match).
ALTER TABLE download_packages ADD COLUMN revision BIGINT NOT NULL DEFAULT 1 CHECK (revision>0);
