CREATE INDEX editorial_media_name_idx ON private_file_versions (site_id,display_name varchar_pattern_ops,version_id) WHERE editorial=TRUE;
