CREATE TABLE form_notification_actions (
    site_id UUID NOT NULL,
    action_key VARCHAR(63) COLLATE "C" NOT NULL,
    version BIGINT NOT NULL CHECK (version > 0),
    sender VARCHAR(254) NOT NULL,
    recipient VARCHAR(254) NOT NULL,
    subject TEXT NOT NULL,
    PRIMARY KEY (site_id, action_key, version)
);
