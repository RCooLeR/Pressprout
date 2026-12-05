ALTER TABLE schema_versions ADD COLUMN has_editorial_field_roles BOOLEAN
    GENERATED ALWAYS AS (JSON_CONTAINS_PATH(definition, 'one', '$[*].edit_roles')) STORED;
