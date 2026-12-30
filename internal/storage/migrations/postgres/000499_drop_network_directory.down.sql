CREATE TABLE IF NOT EXISTS network_directory (
    primary_site_id uuid NOT NULL,
    operator_id uuid,
    PRIMARY KEY (primary_site_id),
    FOREIGN KEY (primary_site_id, operator_id) REFERENCES site_users(site_id, user_id)
);
