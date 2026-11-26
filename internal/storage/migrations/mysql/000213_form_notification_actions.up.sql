CREATE TABLE form_notification_actions (
    site_id BINARY(16) NOT NULL,
    action_key VARBINARY(63) NOT NULL,
    version BIGINT NOT NULL CHECK (version > 0),
    sender VARCHAR(254) CHARACTER SET ascii NOT NULL,
    recipient VARCHAR(254) CHARACTER SET ascii NOT NULL,
    subject TEXT NOT NULL,
    PRIMARY KEY (site_id, action_key, version)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;
