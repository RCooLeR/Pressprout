CREATE TABLE site_api_key_admission (
site_id BINARY(16) NOT NULL,
kind VARBINARY(16) NOT NULL CHECK (kind IN ('issuance','lifecycle','request')),
event_count BIGINT NOT NULL CHECK (event_count>=0 AND event_count<=8000),
dropped_count BIGINT NOT NULL CHECK (dropped_count>=0 AND dropped_count<=9007199254740991),
updated_at DATETIME(6) NOT NULL,
PRIMARY KEY(site_id,kind),
CHECK ((kind='issuance' AND event_count=0 AND dropped_count=0) OR (kind='lifecycle' AND event_count<=2000) OR kind='request')
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;
