-- Old bits: read 1, edit 2, preview 4, publish 8, moderate 16, manage themes
-- 32, review forms 64, design themes 128. New bits: content 1, seo 2, publish
-- 4, media 8, menus 16, taxonomy 32, discussion 64, forms 128, themes 256,
-- analytics 512, downloads 1024, users 2048, settings 4096. Editing becomes
-- content and SEO; reading and previewing come with them.
UPDATE site_roles SET capabilities =
    (CASE WHEN (capabilities & 2)<>0 THEN 3 ELSE 0 END)
    | (CASE WHEN (capabilities & 8)<>0 THEN 4 ELSE 0 END)
    | (CASE WHEN (capabilities & 16)<>0 THEN 64 ELSE 0 END)
    | (CASE WHEN (capabilities & 64)<>0 THEN 128 ELSE 0 END)
    | (CASE WHEN (capabilities & 160)<>0 THEN 256 ELSE 0 END);
