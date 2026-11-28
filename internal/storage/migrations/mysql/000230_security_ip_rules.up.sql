CREATE TABLE security_ip_rules (
site_id BINARY(16) NOT NULL,
rule_id BINARY(16) NOT NULL,
network VARCHAR(43) NOT NULL CHECK (network<>''),
action VARCHAR(5) NOT NULL CHECK (action IN ('allow','block')),
note VARCHAR(200) NOT NULL,
created_at DATETIME(6) NOT NULL,
created_by BINARY(16),
PRIMARY KEY (site_id,rule_id),
UNIQUE KEY security_ip_rules_network (site_id,network)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;
