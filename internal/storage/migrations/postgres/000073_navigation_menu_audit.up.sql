CREATE TABLE navigation_menu_audit (
site_id UUID NOT NULL,
locale VARCHAR(35) COLLATE "C" NOT NULL,
menu_key VARCHAR(64) COLLATE "C" NOT NULL,
version BIGINT NOT NULL CHECK (version > 0),
actor_id UUID NOT NULL,
definition JSONB NOT NULL,
created_at TIMESTAMPTZ NOT NULL,
PRIMARY KEY (site_id, locale, menu_key, version)
);
