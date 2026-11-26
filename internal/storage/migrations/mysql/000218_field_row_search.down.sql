-- require_no_field_row_search
ALTER TABLE content_search_documents DROP COLUMN field_search_text, DROP COLUMN field_policy_version;
