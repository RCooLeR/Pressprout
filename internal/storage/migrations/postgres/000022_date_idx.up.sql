CREATE INDEX published_field_values_date_idx ON published_field_values(field_id,date_value,content_id,revision) WHERE date_value IS NOT NULL;
