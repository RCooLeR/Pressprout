-- An older binary has no built-in modules: its features follow its flags again.
DELETE FROM module_states WHERE module_id NOT LIKE '%.%';
