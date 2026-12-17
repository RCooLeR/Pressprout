DO $$
BEGIN
    LOCK TABLE analytics_settings IN ACCESS EXCLUSIVE MODE;
    IF EXISTS (SELECT 1 FROM analytics_settings WHERE excluded_ips IS NOT NULL AND excluded_ips <> '') THEN
        RAISE EXCEPTION 'clear excluded analytics IPs before downgrading';
    END IF;
    ALTER TABLE analytics_settings DROP COLUMN excluded_ips;
END $$;
