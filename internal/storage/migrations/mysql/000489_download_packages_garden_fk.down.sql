-- require_main_garden_downloads
ALTER TABLE download_packages
    DROP FOREIGN KEY download_packages_garden_fkey,
    DROP KEY download_packages_garden_idx,
    MODIFY COLUMN garden_id BINARY(16) NULL;
