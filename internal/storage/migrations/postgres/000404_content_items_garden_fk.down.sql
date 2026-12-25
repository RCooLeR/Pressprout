ALTER TABLE content_items
    DROP CONSTRAINT content_items_garden_fkey,
    ALTER COLUMN garden_id DROP NOT NULL;
