-- Media, menus, taxonomy, analytics, downloads, users, settings and SEO
-- without content have no earlier bit.
DO $$
BEGIN
    LOCK TABLE site_roles IN ACCESS EXCLUSIVE MODE;
    IF EXISTS (SELECT 1 FROM site_roles WHERE (capabilities & 7736)<>0 OR (capabilities & 3)=2) THEN
        RAISE EXCEPTION 'remove the media, menus, taxonomy, analytics, downloads, users, settings and SEO-only capabilities from custom roles before downgrading';
    END IF;
    UPDATE site_roles SET capabilities =
        (CASE WHEN capabilities<>0 THEN 1 ELSE 0 END)
        | (CASE WHEN (capabilities & 1)<>0 THEN 6 ELSE 0 END)
        | (CASE WHEN (capabilities & 4)<>0 THEN 12 ELSE 0 END)
        | (CASE WHEN (capabilities & 64)<>0 THEN 16 ELSE 0 END)
        | (CASE WHEN (capabilities & 128)<>0 THEN 64 ELSE 0 END)
        | (CASE WHEN (capabilities & 256)<>0 THEN 160 ELSE 0 END);
END $$;
