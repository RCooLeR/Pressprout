-- require_no_garden_redirects
ALTER TABLE external_redirects
    DROP COLUMN target_garden_id;
