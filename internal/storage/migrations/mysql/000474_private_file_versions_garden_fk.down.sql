-- require_main_unshared_media
ALTER TABLE private_file_versions
    DROP FOREIGN KEY private_file_versions_garden_fkey,
    DROP KEY private_file_garden_idx,
    MODIFY COLUMN garden_id BINARY(16) NULL;
