-- require_no_native_lists
ALTER TABLE wordpress_import_items DROP FOREIGN KEY wordpress_list_revision_fk,
  DROP COLUMN list_revision, DROP COLUMN convert_lists;
