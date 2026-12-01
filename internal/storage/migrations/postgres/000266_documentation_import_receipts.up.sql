SET LOCAL lock_timeout = '5s';
SET LOCAL statement_timeout = '120s';
CREATE TABLE documentation_import_receipts (
site_id UUID NOT NULL,
request_id UUID NOT NULL,
fingerprint VARCHAR(64) COLLATE "C" NOT NULL,
actor_id UUID NOT NULL,
receipt TEXT NOT NULL,
PRIMARY KEY(site_id,request_id),
FOREIGN KEY(site_id,actor_id) REFERENCES site_users(site_id,user_id)
);
