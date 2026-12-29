-- require_no_garden_redirect_history
ALTER TABLE external_redirect_audit
    DROP COLUMN target_garden_id;
