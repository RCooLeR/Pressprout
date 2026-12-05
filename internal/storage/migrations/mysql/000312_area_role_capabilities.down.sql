-- require_no_area_only_roles
UPDATE site_roles SET capabilities =
    (CASE WHEN capabilities<>0 THEN 1 ELSE 0 END)
    | (CASE WHEN (capabilities & 1)<>0 THEN 6 ELSE 0 END)
    | (CASE WHEN (capabilities & 4)<>0 THEN 12 ELSE 0 END)
    | (CASE WHEN (capabilities & 64)<>0 THEN 16 ELSE 0 END)
    | (CASE WHEN (capabilities & 128)<>0 THEN 64 ELSE 0 END)
    | (CASE WHEN (capabilities & 256)<>0 THEN 160 ELSE 0 END);
