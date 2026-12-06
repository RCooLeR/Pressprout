-- Built-in modules share module_states with compiled modules: a built-in ID is
-- one segment, a compiled module ID has a dot. Record how an existing
-- installation behaved before modules: everything on except the headless API
-- and site sections, which serve flags kept off, and the saved analytics and
-- consent switches. A new site writes its own list at site init.
INSERT INTO module_states (module_id, enabled) VALUES
 ('aegrail-gate', TRUE),
 ('agents', TRUE),
 ('ai-assistant', TRUE),
 ('analytics', NOT EXISTS (SELECT 1 FROM analytics_settings WHERE NOT enabled)),
 ('api-keys', TRUE),
 ('collaboration', TRUE),
 ('consent', NOT EXISTS (SELECT 1 FROM consent_settings WHERE NOT enabled)),
 ('discussion', TRUE),
 ('downloads', TRUE),
 ('forms', TRUE),
 ('headless-api', FALSE),
 ('image-generation', TRUE),
 ('import', TRUE),
 ('network', TRUE),
 ('quality', TRUE),
 ('sections', FALSE),
 ('semantic-search', TRUE),
 ('sso', TRUE),
 ('syndication', TRUE);
