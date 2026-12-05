UPDATE site_roles SET capabilities =
    (CASE WHEN (capabilities & 2)<>0 THEN 3 ELSE 0 END)
    | (CASE WHEN (capabilities & 8)<>0 THEN 4 ELSE 0 END)
    | (CASE WHEN (capabilities & 16)<>0 THEN 64 ELSE 0 END)
    | (CASE WHEN (capabilities & 64)<>0 THEN 128 ELSE 0 END)
    | (CASE WHEN (capabilities & 160)<>0 THEN 256 ELSE 0 END);
