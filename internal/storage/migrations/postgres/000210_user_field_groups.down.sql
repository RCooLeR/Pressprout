DO $$
BEGIN
    LOCK TABLE user_field_groups IN ACCESS EXCLUSIVE MODE;
    IF EXISTS (SELECT 1 FROM user_field_groups) THEN
        RAISE EXCEPTION 'retained user fields require a verified pre-update backup';
    END IF;
    DROP TABLE user_field_groups;
END $$;
