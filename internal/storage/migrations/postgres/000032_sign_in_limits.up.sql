CREATE TABLE sign_in_limits (
site_id UUID NOT NULL,
bucket BYTEA NOT NULL CHECK (octet_length(bucket) = 32),
attempts INTEGER NOT NULL CHECK (attempts >= 0),
expires_at TIMESTAMPTZ NOT NULL,
PRIMARY KEY (site_id, bucket)
);
