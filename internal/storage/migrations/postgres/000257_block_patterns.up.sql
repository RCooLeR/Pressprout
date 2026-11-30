CREATE TABLE block_patterns (
site_id UUID NOT NULL,
pattern_id UUID NOT NULL,
title VARCHAR(200) NOT NULL CHECK (title<>''),
block_types VARCHAR(2048) COLLATE "C" NOT NULL,
document JSONB NOT NULL,
created_by UUID NOT NULL,
created_at TIMESTAMPTZ NOT NULL,
updated_at TIMESTAMPTZ NOT NULL,
version BIGINT NOT NULL CHECK (version>0),
PRIMARY KEY (site_id,pattern_id),
FOREIGN KEY (site_id,created_by) REFERENCES site_users(site_id,user_id) ON DELETE CASCADE,
CHECK (updated_at>=created_at)
);
CREATE INDEX block_patterns_creator ON block_patterns(site_id,created_by);
