CREATE TABLE type_provision_steps (
type_id BINARY(16) NOT NULL,
step_name VARBINARY(64) NOT NULL,
checksum VARBINARY(64) NOT NULL,
completed_at DATETIME(6) NULL,
PRIMARY KEY (type_id, step_name),
FOREIGN KEY (type_id) REFERENCES content_types(type_id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

