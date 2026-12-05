-- require_no_active_personal_key_capabilities
ALTER TABLE site_api_keys
  DROP CONSTRAINT site_api_keys_capabilities,
  DROP COLUMN capabilities,
  ADD COLUMN scope_type_id BINARY(16),
  ADD COLUMN scope_content_id BINARY(16);
