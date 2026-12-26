-- require_no_garden_look
ALTER TABLE gardens
    DROP CONSTRAINT gardens_nav_menu_check,
    DROP CONSTRAINT gardens_nav_mode_check,
    DROP COLUMN menu_key,
    DROP COLUMN navigation_mode,
    DROP COLUMN token_set,
    DROP COLUMN layout_key;
