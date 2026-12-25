CREATE TABLE garden_former_addresses (
    site_id UUID NOT NULL,
    full_address VARCHAR(120) COLLATE pg_catalog."C" NOT NULL,
    garden_id UUID NOT NULL,
    segments_before_language SMALLINT NOT NULL CHECK (segments_before_language BETWEEN 0 AND 2),
    created_at TIMESTAMP(6) WITH TIME ZONE NOT NULL,
    PRIMARY KEY (site_id, full_address),
    FOREIGN KEY (site_id, garden_id) REFERENCES gardens(site_id, garden_id) ON DELETE CASCADE
);
