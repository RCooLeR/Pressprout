ALTER TABLE wordpress_import_items ADD COLUMN seo_focus_version BIGINT NULL CHECK (seo_focus_version>0);
