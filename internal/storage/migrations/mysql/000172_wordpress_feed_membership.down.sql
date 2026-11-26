-- require_no_wordpress_feed_membership
UPDATE published_items SET wordpress_feed_member=TRUE WHERE NOT wordpress_feed_member;
