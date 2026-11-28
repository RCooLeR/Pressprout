CREATE TABLE site_account_audit (
site_id BINARY(16) NOT NULL,
audit_id BINARY(16) NOT NULL,
actor_id BINARY(16),
action VARCHAR(64) NOT NULL CHECK (action<>''),
user_id BINARY(16),
role_id VARBINARY(48),
details JSON NOT NULL CHECK (JSON_TYPE(details)='OBJECT' AND OCTET_LENGTH(details)<=4096),
created_at DATETIME(6) NOT NULL,
PRIMARY KEY (site_id,audit_id),
KEY site_account_audit_user (site_id,user_id,audit_id),
KEY site_account_audit_role (site_id,role_id,audit_id),
FOREIGN KEY (site_id,actor_id) REFERENCES site_users(site_id,user_id),
FOREIGN KEY (site_id,user_id) REFERENCES site_users(site_id,user_id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;
