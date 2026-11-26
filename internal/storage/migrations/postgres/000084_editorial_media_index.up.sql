CREATE INDEX editorial_media_idx ON private_file_versions (site_id,version_id) WHERE editorial=TRUE;
