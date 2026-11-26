DO $$
BEGIN
  LOCK TABLE content_syndication_subscriptions IN ACCESS EXCLUSIVE MODE;
  IF EXISTS (SELECT 1 FROM content_syndication_subscriptions) THEN
    RAISE EXCEPTION 'retained syndication state requires a verified pre-update backup';
  END IF;
  DROP TABLE content_syndication_subscriptions;
END $$;

