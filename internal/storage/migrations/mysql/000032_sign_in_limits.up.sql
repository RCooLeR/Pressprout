CREATE TABLE sign_in_limits (
site_id BINARY(16) NOT NULL,
bucket BINARY(32) NOT NULL,
attempts INTEGER NOT NULL CHECK (attempts >= 0),
expires_at DATETIME(6) NOT NULL,
PRIMARY KEY (site_id, bucket)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;
