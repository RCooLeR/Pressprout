DO $$
BEGIN
    LOCK TABLE site_users IN ACCESS EXCLUSIVE MODE;
    LOCK TABLE site_user_grants IN SHARE MODE;
    LOCK TABLE site_user_grant_locales IN SHARE MODE;
    IF EXISTS (
        SELECT 1 FROM site_users
        LEFT JOIN (
            SELECT site_id, user_id,
                COUNT(*) AS grant_count,
                MIN(ordinal) AS min_ord,
                MAX(ordinal) AS max_ord,
                SUM(CASE WHEN all_gardens AND all_types AND ends_at IS NULL THEN 1 ELSE 0 END) AS legacy_ok,
                SUM(CASE WHEN all_locales THEN 1 ELSE 0 END) AS all_loc_ok
            FROM site_user_grants
            GROUP BY site_id, user_id
        ) AS gsum ON gsum.site_id = site_users.site_id AND gsum.user_id = site_users.user_id
        LEFT JOIN (
            SELECT site_id, user_id, COUNT(*) AS loc_count
            FROM site_user_grant_locales
            GROUP BY site_id, user_id
        ) AS lsum ON lsum.site_id = site_users.site_id AND lsum.user_id = site_users.user_id
        WHERE site_users.erased_at IS NULL AND (
            COALESCE(gsum.grant_count, 0) <> 1
            OR gsum.min_ord <> 0 OR gsum.max_ord <> 0
            OR gsum.legacy_ok <> 1
            OR (gsum.all_loc_ok = 1 AND COALESCE(lsum.loc_count, 0) <> 0)
            OR (gsum.all_loc_ok = 0 AND COALESCE(lsum.loc_count, 0) <> 1)
        )
    ) THEN
        RAISE EXCEPTION 'accounts with multiple grants, no grants, garden/type limits, multiple languages or end dates cannot be downgraded';
    END IF;
    UPDATE site_users u
    SET role = g.role,
        custom_role = g.custom_role,
        locale = COALESCE((SELECT gl.locale FROM site_user_grant_locales gl WHERE gl.site_id = g.site_id AND gl.user_id = g.user_id AND gl.ordinal = 0), '')
    FROM site_user_grants g
    WHERE g.site_id = u.site_id AND g.user_id = u.user_id AND g.ordinal = 0 AND u.erased_at IS NULL;
END $$;
