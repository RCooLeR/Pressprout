ALTER TABLE wordpress_import_items ADD COLUMN seo_focus_version bigint CHECK (seo_focus_version>0);
