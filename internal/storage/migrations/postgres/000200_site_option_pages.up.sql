CREATE TABLE site_option_pages (
    site_id UUID NOT NULL,
    page_key VARCHAR(64) COLLATE "C" NOT NULL,
    title VARCHAR(160) NOT NULL,
    version BIGINT NOT NULL CHECK (version>0),
    definition JSONB NOT NULL,
    PRIMARY KEY (site_id,page_key)
);
