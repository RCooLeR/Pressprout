CREATE INDEX published_field_values_text_hash_idx ON published_field_values(field_id,text_hash,content_id,revision) WHERE text_hash IS NOT NULL;
