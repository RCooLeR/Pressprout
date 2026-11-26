CREATE TABLE private_file_versions (
site_id UUID NOT NULL,
version_id UUID NOT NULL,
file_id UUID NOT NULL,
checksum CHAR(64) NOT NULL,
byte_length BIGINT NOT NULL CHECK (byte_length>0),
detected_type VARCHAR(128) NOT NULL,
display_name VARCHAR(255) NOT NULL,
created_at TIMESTAMPTZ NOT NULL,
PRIMARY KEY (site_id,version_id)
);
