-- Release times are bookkeeping for pruning: an older binary never prunes,
-- so dropping them loses no article or file data.
DROP TABLE private_blob_releases;
