CREATE TABLE site_option_editions (
    site_id UUID NOT NULL,
    page_key VARCHAR(64) COLLATE "C" NOT NULL,
    locale VARCHAR(35) COLLATE "C" NOT NULL,
    version BIGINT NOT NULL CHECK (version>0),
    fields JSONB NOT NULL,
    PRIMARY KEY (site_id,page_key,locale),
    FOREIGN KEY (site_id,page_key) REFERENCES site_option_pages(site_id,page_key)
);
