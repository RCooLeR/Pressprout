CREATE TABLE type_provision_steps (
type_id UUID NOT NULL,
step_name VARCHAR(64) COLLATE "C" NOT NULL,
checksum VARCHAR(64) COLLATE "C" NOT NULL,
completed_at TIMESTAMP(6) WITH TIME ZONE NULL,
PRIMARY KEY (type_id, step_name),
FOREIGN KEY (type_id) REFERENCES content_types(type_id)
);

