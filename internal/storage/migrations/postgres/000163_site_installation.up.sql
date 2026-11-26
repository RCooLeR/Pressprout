CREATE TABLE site_installation (
singleton INTEGER PRIMARY KEY CHECK (singleton=1),
site_id UUID NOT NULL,
host_id UUID NOT NULL,
post_type_id UUID NOT NULL,
page_type_id UUID NOT NULL
);
