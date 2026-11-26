CREATE TABLE editorial_review_comments (
comment_id BINARY(16) PRIMARY KEY,
site_id BINARY(16) NOT NULL,
review_id BINARY(16) NOT NULL,
request_id BINARY(16) NOT NULL,
author_id BINARY(16) NOT NULL,
body TEXT NOT NULL CHECK (OCTET_LENGTH(body) BETWEEN 1 AND 4000),
created_at DATETIME(6) NOT NULL,
UNIQUE (site_id,request_id),
FOREIGN KEY (site_id,review_id) REFERENCES editorial_reviews(site_id,review_id),
FOREIGN KEY (site_id,author_id) REFERENCES site_users(site_id,user_id)
,
INDEX editorial_review_comment_page(site_id,review_id,comment_id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

