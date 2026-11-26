CREATE TABLE editorial_reviews (
review_id UUID PRIMARY KEY,
site_id UUID NOT NULL,
content_id UUID NOT NULL,
revision BIGINT NOT NULL CHECK (revision>0),
requester_id UUID NOT NULL,
reviewer_id UUID,
state VARCHAR(20) NOT NULL,
version BIGINT NOT NULL,
request_note TEXT NOT NULL CHECK (OCTET_LENGTH(request_note)<=4000),
decision_note TEXT NOT NULL CHECK (OCTET_LENGTH(decision_note)<=4000),
requested_at TIMESTAMPTZ NOT NULL,
decided_by UUID,
decided_at TIMESTAMPTZ,
UNIQUE (site_id, content_id, revision),
FOREIGN KEY (content_id, site_id) REFERENCES content_items(content_id, site_id),
FOREIGN KEY (content_id, revision) REFERENCES article_revisions(content_id, revision),
FOREIGN KEY (site_id, requester_id) REFERENCES site_users(site_id, user_id),
FOREIGN KEY (site_id, reviewer_id) REFERENCES site_users(site_id, user_id),
FOREIGN KEY (site_id, decided_by) REFERENCES site_users(site_id, user_id),
CHECK (reviewer_id IS NULL OR reviewer_id<>requester_id),
CHECK (decided_by IS NULL OR (decided_by<>requester_id AND (reviewer_id IS NULL OR decided_by=reviewer_id))),
CHECK ((state='pending' AND version=1 AND decided_by IS NULL AND decided_at IS NULL AND decision_note='')
    OR (state IN ('approved','changes_requested') AND version=2 AND decided_by IS NOT NULL AND decided_at IS NOT NULL))
);
CREATE UNIQUE INDEX editorial_review_site_queue ON editorial_reviews(site_id,review_id);
CREATE INDEX editorial_review_content_queue ON editorial_reviews(site_id,content_id,review_id);
CREATE INDEX editorial_review_state_queue ON editorial_reviews(site_id,state,review_id);
CREATE INDEX editorial_review_assigned_queue ON editorial_reviews(site_id,reviewer_id,review_id);

