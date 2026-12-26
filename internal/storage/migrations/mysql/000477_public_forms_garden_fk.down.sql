-- require_main_unshared_forms
ALTER TABLE public_forms
    DROP FOREIGN KEY public_forms_garden_fkey,
    DROP KEY public_forms_garden_idx,
    MODIFY COLUMN garden_id BINARY(16) NULL;
