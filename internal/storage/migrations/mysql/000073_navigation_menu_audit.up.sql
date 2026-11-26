CREATE TABLE navigation_menu_audit (
site_id BINARY(16) NOT NULL,
locale VARCHAR(35) NOT NULL,
menu_key VARCHAR(64) NOT NULL,
version BIGINT NOT NULL CHECK (version > 0),
actor_id BINARY(16) NOT NULL,
definition JSON NOT NULL,
created_at DATETIME(6) NOT NULL,
PRIMARY KEY (site_id, locale, menu_key, version)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;
