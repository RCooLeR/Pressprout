CREATE TABLE mail_templates (
site_id UUID NOT NULL,
notification VARCHAR(64) COLLATE "C" NOT NULL,
locale VARCHAR(35) COLLATE "C" NOT NULL,
version BIGINT NOT NULL CHECK (version>0),
subject VARCHAR(200) NOT NULL CHECK (subject<>''),
body TEXT NOT NULL CHECK (body<>'' AND octet_length(body)<=16384),
updated_at TIMESTAMPTZ NOT NULL,
updated_by UUID,
PRIMARY KEY (site_id,notification,locale)
);
