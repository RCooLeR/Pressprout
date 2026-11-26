ALTER TABLE wordpress_import_items
  ADD COLUMN convert_lists BOOLEAN NOT NULL DEFAULT FALSE,
  ADD COLUMN list_revision BIGINT,
  ADD CONSTRAINT wordpress_list_revision_fk FOREIGN KEY (content_id,list_revision)
    REFERENCES article_revisions(content_id,revision);
