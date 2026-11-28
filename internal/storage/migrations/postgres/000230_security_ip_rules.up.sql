CREATE TABLE security_ip_rules (
site_id UUID NOT NULL,
rule_id UUID NOT NULL,
network VARCHAR(43) COLLATE "C" NOT NULL CHECK (network<>''),
action VARCHAR(5) COLLATE "C" NOT NULL CHECK (action IN ('allow','block')),
note VARCHAR(200) NOT NULL,
created_at TIMESTAMPTZ NOT NULL,
created_by UUID,
PRIMARY KEY (site_id,rule_id),
UNIQUE (site_id,network)
);
