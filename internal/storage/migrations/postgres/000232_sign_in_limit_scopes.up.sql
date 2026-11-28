ALTER TABLE sign_in_limits ADD COLUMN scope VARCHAR(32) COLLATE "C" CHECK (scope<>''),
ADD COLUMN attempt_limit INTEGER CHECK (attempt_limit>0);
