ALTER TABLE schema_versions ADD COLUMN has_editorial_field_roles boolean
    GENERATED ALWAYS AS (definition @? '$[*].edit_roles') STORED;
