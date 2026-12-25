ALTER TABLE content_items
    DROP INDEX content_items_garden_fk_idx,
    DROP COLUMN garden_id;
