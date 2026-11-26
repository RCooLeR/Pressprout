INSERT INTO {{prefix}}projections(site_id,consumer,content_id,projection_version,publication_generation,revision,projection_data)
SELECT site_id,consumer,content_id,projection_version,publication_generation,revision,projection_data
FROM module_projections WHERE consumer='library.resource-tools.project'
ON CONFLICT (site_id,consumer,content_id,projection_version) DO NOTHING;
