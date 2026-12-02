CREATE TABLE site_api_key_events (
site_id UUID NOT NULL,
event_id UUID NOT NULL,
pool VARCHAR(16) COLLATE "C" NOT NULL CHECK (pool IN ('lifecycle','request')),
key_id UUID,
actor_id UUID,
owner_id UUID,
operation_id VARCHAR(16) COLLATE "C" NOT NULL CHECK (operation_id IN ('','article','save','unsupported')),
action VARCHAR(32) COLLATE "C" NOT NULL CHECK (action IN ('created','rotated','reduced','revoked','retired','restore_disarmed','owner_erased','read_prepared','save_committed','release_authorized','refused')),
outcome VARCHAR(24) COLLATE "C" NOT NULL CHECK (outcome IN ('committed','prepared','authorized','refused','unknown')),
reason VARCHAR(32) COLLATE "C" NOT NULL CHECK (reason IN ('','expired','owner_changed','restore','owner_erased','owner_revoked','operator_revoked','scope','credentials','conflict','unavailable','unsupported','origin','transport','ambiguous','invalid')),
key_version BIGINT NOT NULL CHECK (key_version>=0 AND key_version<=9007199254740991),
target_id UUID,
correlation_id UUID NOT NULL,
created_at TIMESTAMPTZ NOT NULL,
PRIMARY KEY(site_id,event_id),
CHECK (pool<>'lifecycle' OR (key_id IS NOT NULL AND owner_id IS NOT NULL))
);
CREATE INDEX site_api_key_events_pool ON site_api_key_events(site_id,pool,created_at,event_id);
CREATE INDEX site_api_key_events_key ON site_api_key_events(site_id,key_id,created_at,event_id);
