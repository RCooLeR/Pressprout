-- The name of the agent that saved a revision for its editor, shown as
-- "Claude, on behalf of Olena". NULL for a revision a person saved.
ALTER TABLE article_revisions ADD COLUMN agent_name VARCHAR(128);
