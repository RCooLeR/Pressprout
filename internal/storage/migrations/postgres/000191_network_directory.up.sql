CREATE TABLE network_directory (
primary_site_id UUID PRIMARY KEY,
operator_id UUID,
FOREIGN KEY (primary_site_id,operator_id) REFERENCES site_users(site_id,user_id)
);
