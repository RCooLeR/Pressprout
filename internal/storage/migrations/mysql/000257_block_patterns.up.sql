CREATE TABLE block_patterns (
site_id BINARY(16) NOT NULL,
pattern_id BINARY(16) NOT NULL,
title VARCHAR(200) NOT NULL CHECK (title<>''),
block_types VARCHAR(2048) NOT NULL,
document JSON NOT NULL,
created_by BINARY(16) NOT NULL,
created_at DATETIME(6) NOT NULL,
updated_at DATETIME(6) NOT NULL,
version BIGINT NOT NULL CHECK (version>0),
PRIMARY KEY (site_id,pattern_id),
KEY block_patterns_creator (site_id,created_by),
FOREIGN KEY (site_id,created_by) REFERENCES site_users(site_id,user_id) ON DELETE CASCADE,
CHECK (updated_at>=created_at)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;
