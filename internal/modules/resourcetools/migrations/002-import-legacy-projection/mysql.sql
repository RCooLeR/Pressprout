INSERT INTO {{prefix}}projections(site_id,consumer,content_id,projection_version,publication_generation,revision,projection_data)
SELECT site_id,consumer,content_id,projection_version,publication_generation,revision,projection_data
FROM module_projections WHERE consumer='library.resource-tools.project'
ON DUPLICATE KEY UPDATE projection_version={{prefix}}projections.projection_version;
