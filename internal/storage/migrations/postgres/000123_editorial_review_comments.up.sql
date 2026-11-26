CREATE TABLE editorial_review_comments (
comment_id UUID PRIMARY KEY,
site_id UUID NOT NULL,
review_id UUID NOT NULL,
request_id UUID NOT NULL,
author_id UUID NOT NULL,
body TEXT NOT NULL CHECK (OCTET_LENGTH(body) BETWEEN 1 AND 4000),
created_at TIMESTAMPTZ NOT NULL,
UNIQUE (site_id,request_id),
FOREIGN KEY (site_id,review_id) REFERENCES editorial_reviews(site_id,review_id),
FOREIGN KEY (site_id,author_id) REFERENCES site_users(site_id,user_id)
);
CREATE INDEX editorial_review_comment_page ON editorial_review_comments(site_id,review_id,comment_id);

