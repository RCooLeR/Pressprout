CREATE TABLE editing_settings (
 site_id BINARY(16) PRIMARY KEY,
 exclusive_editing BOOLEAN NOT NULL,
 version BIGINT NOT NULL CHECK(version>0)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;
