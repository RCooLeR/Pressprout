ALTER TABLE routes ADD COLUMN redirect_status SMALLINT NOT NULL DEFAULT 308,
ADD CONSTRAINT routes_redirect_status_valid CHECK (redirect_status IN (301,302,307,308) AND (kind='redirect' OR redirect_status=308));
