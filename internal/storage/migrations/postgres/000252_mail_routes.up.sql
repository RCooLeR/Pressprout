CREATE TABLE mail_routes (
site_id UUID PRIMARY KEY,
version BIGINT NOT NULL CHECK (version>0),
document TEXT NOT NULL CHECK (octet_length(document) BETWEEN 2 AND 262144),
updated_at TIMESTAMPTZ NOT NULL,
updated_by UUID
);
