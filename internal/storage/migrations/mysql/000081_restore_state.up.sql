CREATE TABLE pressprout_restore_state (
  singleton INTEGER PRIMARY KEY CHECK (singleton=1),
  site_id VARCHAR(36) NOT NULL,
  cache_epoch VARCHAR(36) NOT NULL,
  runtime_digest CHAR(64) NOT NULL,
  phase VARCHAR(10) NOT NULL CHECK (phase IN ('restoring','verified','ready'))
) ENGINE=InnoDB;
