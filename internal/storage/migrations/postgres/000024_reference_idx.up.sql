CREATE INDEX published_field_values_reference_idx ON published_field_values(field_id,reference_value,content_id,revision) WHERE reference_value IS NOT NULL;
