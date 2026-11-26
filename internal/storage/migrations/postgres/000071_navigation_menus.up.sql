CREATE TABLE navigation_menus (
site_id UUID NOT NULL,
locale VARCHAR(35) COLLATE "C" NOT NULL,
menu_key VARCHAR(64) COLLATE "C" NOT NULL,
version BIGINT NOT NULL CHECK (version > 0),
definition JSONB NOT NULL,
PRIMARY KEY (site_id, locale, menu_key)
);
