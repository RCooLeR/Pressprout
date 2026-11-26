CREATE TABLE article_revisions (
content_id UUID NOT NULL,
revision BIGINT NOT NULL CHECK (revision>0),
type_id UUID NOT NULL,
schema_version BIGINT NOT NULL CHECK (schema_version>0),
title VARCHAR(1024) NOT NULL,
slug VARCHAR(512) NOT NULL,
body TEXT NOT NULL,
fields JSONB NOT NULL,
editor_id UUID NOT NULL,
created_at TIMESTAMP(6) WITH TIME ZONE NOT NULL,
PRIMARY KEY(content_id,revision),
FOREIGN KEY(content_id,type_id) REFERENCES content_items(content_id,type_id),
FOREIGN KEY(type_id,schema_version) REFERENCES schema_versions(type_id,schema_version)
);
