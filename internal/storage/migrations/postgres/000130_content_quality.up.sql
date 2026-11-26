CREATE TABLE content_quality_findings (
site_id UUID NOT NULL,
finding_id UUID NOT NULL,
content_id UUID NOT NULL,
rule VARCHAR(32) COLLATE "C" NOT NULL,
occurrence VARCHAR(256) COLLATE "C" NOT NULL,
target_path VARCHAR(1024) NOT NULL,
state VARCHAR(8) NOT NULL CHECK (state IN ('open','resolved')),
finding_version BIGINT NOT NULL CHECK (finding_version > 0),
first_revision BIGINT NOT NULL CHECK (first_revision > 0),
checked_revision BIGINT NOT NULL,
assignee_id UUID,
opened_at TIMESTAMPTZ NOT NULL,
checked_at TIMESTAMPTZ NOT NULL,
resolved_at TIMESTAMPTZ,
PRIMARY KEY (site_id,finding_id),
UNIQUE (site_id,content_id,rule,occurrence),
FOREIGN KEY (content_id,site_id) REFERENCES content_items(content_id,site_id),
FOREIGN KEY (site_id,assignee_id) REFERENCES site_users(site_id,user_id),
CHECK ((state='open' AND resolved_at IS NULL) OR (state='resolved' AND resolved_at IS NOT NULL)),
CHECK (checked_revision >= first_revision)
);

CREATE INDEX content_quality_queue ON content_quality_findings(site_id,state,finding_id);
CREATE INDEX content_quality_assignee_queue ON content_quality_findings(site_id,assignee_id,state,finding_id);
CREATE INDEX content_quality_article_queue ON content_quality_findings(site_id,content_id,finding_id);
