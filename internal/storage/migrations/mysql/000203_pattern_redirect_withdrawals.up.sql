CREATE TABLE pattern_redirect_withdrawals (
site_id BINARY(16) NOT NULL,
host_id BINARY(16) NOT NULL,
normalized_path VARBINARY(512) NOT NULL,
PRIMARY KEY (site_id,host_id,normalized_path)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;
