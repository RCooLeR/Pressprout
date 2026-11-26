DO $$
BEGIN
    LOCK TABLE pattern_redirect_withdrawals IN ACCESS EXCLUSIVE MODE;
    IF EXISTS (SELECT 1 FROM pattern_redirect_withdrawals) THEN
        RAISE EXCEPTION 'retained pattern redirect withdrawals require a verified pre-update backup';
    END IF;
    DROP TABLE pattern_redirect_withdrawals;
END $$;
