CREATE TABLE garden_types (
    site_id UUID NOT NULL,
    garden_id UUID NOT NULL,
    type_id UUID NOT NULL,
    PRIMARY KEY (site_id, garden_id, type_id),
    FOREIGN KEY (site_id, garden_id) REFERENCES gardens(site_id, garden_id) ON DELETE CASCADE,
    FOREIGN KEY (type_id, site_id) REFERENCES content_types(type_id, site_id) ON DELETE CASCADE
);
