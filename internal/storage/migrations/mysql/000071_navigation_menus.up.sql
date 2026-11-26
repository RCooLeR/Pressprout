CREATE TABLE navigation_menus (
site_id BINARY(16) NOT NULL,
locale VARCHAR(35) NOT NULL,
menu_key VARCHAR(64) NOT NULL,
version BIGINT NOT NULL CHECK (version > 0),
definition JSON NOT NULL,
PRIMARY KEY (site_id, locale, menu_key)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;
