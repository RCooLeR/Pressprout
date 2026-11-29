CREATE TABLE site_mail_settings (
site_id UUID PRIMARY KEY,
version BIGINT NOT NULL CHECK (version>0),
notification_sender VARCHAR(254) COLLATE "C" NOT NULL,
desk_origin VARCHAR(255) COLLATE "C" NOT NULL,
locale VARCHAR(35) COLLATE "C" NOT NULL CHECK (locale<>''),
updated_at TIMESTAMPTZ NOT NULL,
updated_by UUID
);
