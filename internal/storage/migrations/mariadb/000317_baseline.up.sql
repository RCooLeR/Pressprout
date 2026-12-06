-- Pressprout core schema baseline. It replaces migrations 1 through 317, so a new database
-- starts at version 317 and later migrations follow from 318. It was generated from the
-- schema the old chain produced on MariaDB 11.4; the squash commit records the proof that both
-- give the same schema on every supported engine version.

SET FOREIGN_KEY_CHECKS=0;

CREATE TABLE `analytics_article_days` (
  `site_id` binary(16) NOT NULL,
  `utc_day` int(11) NOT NULL,
  `host_id` binary(16) NOT NULL,
  `content_id` binary(16) NOT NULL,
  `locale` varbinary(35) NOT NULL,
  `views` bigint(20) NOT NULL CHECK (`views` > 0),
  PRIMARY KEY (`site_id`,`utc_day`,`host_id`,`content_id`),
  UNIQUE KEY `site_id` (`site_id`,`content_id`,`utc_day`,`host_id`),
  CONSTRAINT `analytics_article_days_ibfk_1` FOREIGN KEY (`site_id`, `utc_day`, `host_id`) REFERENCES `analytics_days` (`site_id`, `utc_day`, `host_id`) ON DELETE CASCADE
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `analytics_days` (
  `site_id` binary(16) NOT NULL,
  `utc_day` int(11) NOT NULL,
  `host_id` binary(16) NOT NULL,
  `views` bigint(20) NOT NULL DEFAULT 0 CHECK (`views` >= 0),
  `referred_views` bigint(20) NOT NULL DEFAULT 0 CHECK (`referred_views` >= 0),
  `direct_views` bigint(20) NOT NULL DEFAULT 0 CHECK (`direct_views` >= 0),
  `internal_views` bigint(20) NOT NULL DEFAULT 0 CHECK (`internal_views` >= 0),
  `other_referrer_views` bigint(20) NOT NULL DEFAULT 0 CHECK (`other_referrer_views` >= 0),
  `searches` bigint(20) NOT NULL DEFAULT 0 CHECK (`searches` >= 0),
  `empty_searches` bigint(20) NOT NULL DEFAULT 0 CHECK (`empty_searches` >= 0),
  `other_searches` bigint(20) NOT NULL DEFAULT 0 CHECK (`other_searches` >= 0),
  `bot_requests` bigint(20) NOT NULL DEFAULT 0 CHECK (`bot_requests` >= 0),
  `listing_views` bigint(20) NOT NULL DEFAULT 0 CHECK (`listing_views` >= 0),
  `search_views` bigint(20) NOT NULL DEFAULT 0 CHECK (`search_views` >= 0),
  `social_views` bigint(20) NOT NULL DEFAULT 0 CHECK (`social_views` >= 0),
  PRIMARY KEY (`site_id`,`utc_day`,`host_id`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `analytics_listing_days` (
  `site_id` binary(16) NOT NULL,
  `utc_day` int(11) NOT NULL,
  `host_id` binary(16) NOT NULL,
  `listing_kind` varbinary(16) NOT NULL CHECK (`listing_kind` in ('home','archive','posts','type','term')),
  `listing_ref` varbinary(129) NOT NULL,
  `locale` varbinary(35) NOT NULL,
  `views` bigint(20) NOT NULL CHECK (`views` > 0),
  PRIMARY KEY (`site_id`,`utc_day`,`host_id`,`listing_kind`,`listing_ref`,`locale`),
  CONSTRAINT `analytics_listing_days_ibfk_1` FOREIGN KEY (`site_id`, `utc_day`, `host_id`) REFERENCES `analytics_days` (`site_id`, `utc_day`, `host_id`) ON DELETE CASCADE
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `analytics_referrer_days` (
  `site_id` binary(16) NOT NULL,
  `utc_day` int(11) NOT NULL,
  `host_id` binary(16) NOT NULL,
  `referrer_host` varbinary(253) NOT NULL CHECK (`referrer_host` <> ''),
  `views` bigint(20) NOT NULL CHECK (`views` > 0),
  PRIMARY KEY (`site_id`,`utc_day`,`host_id`,`referrer_host`),
  CONSTRAINT `analytics_referrer_days_ibfk_1` FOREIGN KEY (`site_id`, `utc_day`, `host_id`) REFERENCES `analytics_days` (`site_id`, `utc_day`, `host_id`) ON DELETE CASCADE
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `analytics_search_days` (
  `site_id` binary(16) NOT NULL,
  `utc_day` int(11) NOT NULL,
  `host_id` binary(16) NOT NULL,
  `locale` varbinary(35) NOT NULL,
  `term` varbinary(256) NOT NULL CHECK (`term` <> ''),
  `searches` bigint(20) NOT NULL CHECK (`searches` > 0),
  `empty_searches` bigint(20) NOT NULL CHECK (`empty_searches` >= 0),
  PRIMARY KEY (`site_id`,`utc_day`,`host_id`,`locale`,`term`),
  CONSTRAINT `analytics_search_days_ibfk_1` FOREIGN KEY (`site_id`, `utc_day`, `host_id`) REFERENCES `analytics_days` (`site_id`, `utc_day`, `host_id`) ON DELETE CASCADE,
  CONSTRAINT `CONSTRAINT_1` CHECK (`empty_searches` <= `searches`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `analytics_settings` (
  `site_id` binary(16) NOT NULL,
  `enabled` tinyint(1) NOT NULL,
  `settings_version` bigint(20) NOT NULL CHECK (`settings_version` > 0),
  `updated_at` datetime(6) NOT NULL,
  `not_found_monitor` tinyint(1) NOT NULL DEFAULT 1,
  PRIMARY KEY (`site_id`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `article_password_policies` (
  `site_id` binary(16) NOT NULL,
  `content_id` binary(16) NOT NULL,
  `host_id` binary(16) NOT NULL,
  `canonical_path` varbinary(512) NOT NULL CHECK (octet_length(`canonical_path`) > 0),
  `revision` bigint(20) NOT NULL CHECK (`revision` > 0),
  `publication_generation` bigint(20) NOT NULL CHECK (`publication_generation` > 0),
  `verifier` varbinary(255) NOT NULL CHECK (octet_length(`verifier`) > 0),
  `signing_key` varbinary(32) NOT NULL CHECK (octet_length(`signing_key`) = 32),
  PRIMARY KEY (`site_id`,`content_id`),
  KEY `content_id` (`content_id`,`site_id`),
  CONSTRAINT `article_password_policies_ibfk_1` FOREIGN KEY (`content_id`, `site_id`) REFERENCES `content_items` (`content_id`, `site_id`) ON DELETE CASCADE
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `article_quality_policies` (
  `site_id` binary(16) NOT NULL,
  `content_id` binary(16) NOT NULL,
  `version` bigint(20) NOT NULL CHECK (`version` > 0),
  `review_due_at` datetime(6) DEFAULT NULL,
  `source_content_id` binary(16) DEFAULT NULL,
  `source_revision` bigint(20) DEFAULT NULL,
  PRIMARY KEY (`site_id`,`content_id`),
  KEY `content_id` (`content_id`,`site_id`),
  KEY `source_content_id` (`source_content_id`,`site_id`),
  KEY `source_content_id_2` (`source_content_id`,`source_revision`),
  CONSTRAINT `article_quality_policies_ibfk_1` FOREIGN KEY (`content_id`, `site_id`) REFERENCES `content_items` (`content_id`, `site_id`),
  CONSTRAINT `article_quality_policies_ibfk_2` FOREIGN KEY (`source_content_id`, `site_id`) REFERENCES `content_items` (`content_id`, `site_id`),
  CONSTRAINT `article_quality_policies_ibfk_3` FOREIGN KEY (`source_content_id`, `source_revision`) REFERENCES `article_revisions` (`content_id`, `revision`),
  CONSTRAINT `CONSTRAINT_1` CHECK (`source_content_id` is null and `source_revision` is null or `source_content_id` is not null and `source_revision` is not null and `source_revision` > 0 and `source_content_id` <> `content_id`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `article_redirect_removals` (
  `site_id` binary(16) NOT NULL,
  `host_id` binary(16) NOT NULL,
  `normalized_path` varbinary(512) NOT NULL,
  PRIMARY KEY (`site_id`,`host_id`,`normalized_path`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `article_revisions` (
  `content_id` binary(16) NOT NULL,
  `revision` bigint(20) NOT NULL CHECK (`revision` > 0),
  `type_id` binary(16) NOT NULL,
  `schema_version` bigint(20) NOT NULL CHECK (`schema_version` > 0),
  `title` varchar(1024) NOT NULL,
  `slug` varchar(512) NOT NULL,
  `body` longtext NOT NULL,
  `fields` longtext NOT NULL CHECK (json_valid(`fields`)),
  `editor_id` binary(16) NOT NULL,
  `created_at` datetime(6) NOT NULL,
  `layout_key` varchar(64) DEFAULT NULL,
  `featured_image_version_id` binary(16) DEFAULT NULL,
  `has_public_article_links` tinyint(1) NOT NULL DEFAULT 0,
  `module_overrides` text DEFAULT NULL,
  PRIMARY KEY (`content_id`,`revision`),
  KEY `content_id` (`content_id`,`type_id`),
  KEY `type_id` (`type_id`,`schema_version`),
  CONSTRAINT `article_revisions_ibfk_1` FOREIGN KEY (`content_id`, `type_id`) REFERENCES `content_items` (`content_id`, `type_id`),
  CONSTRAINT `article_revisions_ibfk_2` FOREIGN KEY (`type_id`, `schema_version`) REFERENCES `schema_versions` (`type_id`, `schema_version`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `article_seo_focus` (
  `site_id` binary(16) NOT NULL,
  `content_id` binary(16) NOT NULL,
  `version` bigint(20) NOT NULL CHECK (`version` > 0),
  `phrases` longtext NOT NULL CHECK (json_type(`phrases`) = 'ARRAY' and json_length(`phrases`) <= 6),
  `related` longtext DEFAULT NULL CHECK (`related` is null or json_type(`related`) = 'ARRAY' and json_length(`related`) between 1 and 32),
  PRIMARY KEY (`site_id`,`content_id`),
  KEY `content_id` (`content_id`,`site_id`),
  CONSTRAINT `article_seo_focus_ibfk_1` FOREIGN KEY (`content_id`, `site_id`) REFERENCES `content_items` (`content_id`, `site_id`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `audit_entries` (
  `audit_id` binary(16) NOT NULL,
  `site_id` binary(16) NOT NULL,
  `content_id` binary(16) NOT NULL,
  `actor_id` binary(16) NOT NULL,
  `action` varchar(64) NOT NULL,
  `revision` bigint(20) NOT NULL CHECK (`revision` > 0),
  `publication_generation` bigint(20) NOT NULL CHECK (`publication_generation` > 0),
  `created_at` datetime(6) NOT NULL,
  PRIMARY KEY (`audit_id`),
  KEY `content_id` (`content_id`,`site_id`),
  CONSTRAINT `audit_entries_ibfk_1` FOREIGN KEY (`content_id`, `site_id`) REFERENCES `content_items` (`content_id`, `site_id`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `block_patterns` (
  `site_id` binary(16) NOT NULL,
  `pattern_id` binary(16) NOT NULL,
  `title` varchar(200) NOT NULL CHECK (`title` <> ''),
  `block_types` varchar(2048) NOT NULL,
  `document` longtext NOT NULL CHECK (json_valid(`document`)),
  `created_by` binary(16) NOT NULL,
  `created_at` datetime(6) NOT NULL,
  `updated_at` datetime(6) NOT NULL,
  `version` bigint(20) NOT NULL CHECK (`version` > 0),
  PRIMARY KEY (`site_id`,`pattern_id`),
  KEY `block_patterns_creator` (`site_id`,`created_by`),
  CONSTRAINT `block_patterns_ibfk_1` FOREIGN KEY (`site_id`, `created_by`) REFERENCES `site_users` (`site_id`, `user_id`) ON DELETE CASCADE,
  CONSTRAINT `CONSTRAINT_1` CHECK (`updated_at` >= `created_at`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `consent_policies` (
  `site_id` binary(16) NOT NULL,
  `epoch` varchar(64) NOT NULL,
  `policy_version` bigint(20) NOT NULL CHECK (`policy_version` > 0),
  `policy_json` longtext NOT NULL,
  `created_at` datetime(6) NOT NULL,
  PRIMARY KEY (`site_id`,`epoch`,`policy_version`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `consent_receipts` (
  `site_id` binary(16) NOT NULL,
  `event_id` varchar(128) NOT NULL,
  `receipt_id` varchar(128) NOT NULL,
  `epoch` varchar(64) NOT NULL,
  `policy_version` bigint(20) NOT NULL,
  `receipt_json` longtext NOT NULL,
  `received_at` datetime(6) NOT NULL,
  `expires_at` datetime(6) NOT NULL,
  PRIMARY KEY (`site_id`,`epoch`,`event_id`),
  UNIQUE KEY `site_id` (`site_id`,`receipt_id`),
  KEY `site_id_2` (`site_id`,`epoch`,`policy_version`),
  KEY `consent_receipts_expiry` (`site_id`,`expires_at`),
  CONSTRAINT `consent_receipts_ibfk_1` FOREIGN KEY (`site_id`, `epoch`, `policy_version`) REFERENCES `consent_policies` (`site_id`, `epoch`, `policy_version`),
  CONSTRAINT `CONSTRAINT_1` CHECK (`expires_at` > `received_at`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `consent_settings` (
  `site_id` binary(16) NOT NULL,
  `enabled` tinyint(1) NOT NULL,
  `notices_json` longtext NOT NULL,
  `choice_ttl_days` int(11) NOT NULL CHECK (`choice_ttl_days` between 1 and 730),
  `receipt_retention_days` int(11) NOT NULL CHECK (`receipt_retention_days` between 1 and 3650),
  `services_json` longtext NOT NULL,
  `settings_version` bigint(20) NOT NULL CHECK (`settings_version` between 0 and 4503599627370494),
  `regional_policy_json` longtext DEFAULT NULL,
  `vendors_json` longtext DEFAULT NULL,
  PRIMARY KEY (`site_id`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `content_items` (
  `content_id` binary(16) NOT NULL,
  `site_id` binary(16) NOT NULL,
  `type_id` binary(16) NOT NULL,
  `locale` varbinary(35) NOT NULL,
  `translation_group_id` binary(16) NOT NULL,
  `owner_id` binary(16) NOT NULL,
  `draft_revision` bigint(20) NOT NULL DEFAULT 0 CHECK (`draft_revision` >= 0),
  `concurrency_version` bigint(20) NOT NULL DEFAULT 1 CHECK (`concurrency_version` > 0),
  `publication_generation` bigint(20) NOT NULL DEFAULT 0 CHECK (`publication_generation` >= 0),
  `trashed` tinyint(1) NOT NULL DEFAULT 0,
  PRIMARY KEY (`content_id`),
  UNIQUE KEY `content_id` (`content_id`,`type_id`),
  UNIQUE KEY `content_id_2` (`content_id`,`site_id`,`type_id`,`locale`),
  UNIQUE KEY `content_id_3` (`content_id`,`site_id`),
  UNIQUE KEY `site_id` (`site_id`,`translation_group_id`,`locale`),
  KEY `type_id` (`type_id`,`site_id`),
  KEY `translation_group_id` (`translation_group_id`,`site_id`,`type_id`),
  KEY `content_trash_idx` (`site_id`,`trashed`,`content_id`),
  CONSTRAINT `content_items_ibfk_1` FOREIGN KEY (`type_id`, `site_id`) REFERENCES `content_types` (`type_id`, `site_id`),
  CONSTRAINT `content_items_ibfk_2` FOREIGN KEY (`translation_group_id`, `site_id`, `type_id`) REFERENCES `translation_groups` (`translation_group_id`, `site_id`, `type_id`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `content_promotion_links` (
  `site_id` binary(16) NOT NULL,
  `source_site_id` binary(16) NOT NULL,
  `source_content_id` binary(16) NOT NULL,
  `target_content_id` binary(16) NOT NULL,
  `source_revision` bigint(20) NOT NULL CHECK (`source_revision` > 0),
  `source_document` longtext NOT NULL,
  `override_paths` longtext NOT NULL,
  `detached` tinyint(1) NOT NULL DEFAULT 0,
  `source_kind` varbinary(16) NOT NULL DEFAULT 'site',
  PRIMARY KEY (`site_id`,`source_kind`,`source_site_id`,`source_content_id`),
  UNIQUE KEY `site_id` (`site_id`,`target_content_id`),
  KEY `target_content_id` (`target_content_id`,`site_id`),
  CONSTRAINT `content_promotion_links_ibfk_1` FOREIGN KEY (`target_content_id`, `site_id`) REFERENCES `content_items` (`content_id`, `site_id`),
  CONSTRAINT `content_promotion_source_kind` CHECK (`source_kind` in ('site','repository'))
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `content_promotion_receipts` (
  `site_id` binary(16) NOT NULL,
  `request_id` binary(16) NOT NULL,
  `fingerprint` varchar(64) NOT NULL,
  `actor_id` binary(16) NOT NULL,
  `receipt` longtext NOT NULL,
  PRIMARY KEY (`site_id`,`request_id`),
  KEY `site_id` (`site_id`,`actor_id`),
  CONSTRAINT `content_promotion_receipts_ibfk_1` FOREIGN KEY (`site_id`, `actor_id`) REFERENCES `site_users` (`site_id`, `user_id`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `content_purges` (
  `site_id` binary(16) NOT NULL,
  `content_id` binary(16) NOT NULL,
  `type_id` binary(16) NOT NULL,
  `locale` varbinary(35) NOT NULL,
  `translation_group_id` binary(16) NOT NULL,
  `owner_id` binary(16) NOT NULL,
  `actor_id` binary(16) NOT NULL,
  `revisions` bigint(20) NOT NULL CHECK (`revisions` >= 0),
  `publication_generation` bigint(20) NOT NULL CHECK (`publication_generation` >= 0),
  `audit_entries` bigint(20) NOT NULL CHECK (`audit_entries` >= 0),
  `first_revision_at` datetime(6) DEFAULT NULL,
  `wordpress_source_key` varbinary(128) DEFAULT NULL,
  `wordpress_external_id` bigint(20) DEFAULT NULL CHECK (`wordpress_external_id` > 0),
  `purged_at` datetime(6) NOT NULL,
  `source_kind` varbinary(16) DEFAULT NULL,
  `source_id` binary(16) DEFAULT NULL,
  `source_content_id` binary(16) DEFAULT NULL,
  `source_revision` bigint(20) DEFAULT NULL,
  PRIMARY KEY (`site_id`,`content_id`),
  UNIQUE KEY `content_purge_repository_identity` (`site_id`,`source_kind`,`source_id`,`source_content_id`),
  KEY `content_purges_site_time_idx` (`site_id`,`purged_at`,`content_id`),
  CONSTRAINT `content_purge_repository_source` CHECK (`source_kind` is null and `source_id` is null and `source_content_id` is null and `source_revision` is null or `source_kind` is not null and `source_kind` = 'repository' and `source_id` is not null and `source_id` <> X'00000000000000000000000000000000' and `source_content_id` is not null and `source_content_id` <> X'00000000000000000000000000000000' and `source_revision` is not null and `source_revision` > 0)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `content_quality_findings` (
  `site_id` binary(16) NOT NULL,
  `finding_id` binary(16) NOT NULL,
  `content_id` binary(16) NOT NULL,
  `rule` varbinary(32) NOT NULL,
  `occurrence` varbinary(256) NOT NULL,
  `target_path` varchar(1024) NOT NULL,
  `state` varchar(8) NOT NULL CHECK (`state` in ('open','resolved')),
  `finding_version` bigint(20) NOT NULL CHECK (`finding_version` > 0),
  `first_revision` bigint(20) NOT NULL CHECK (`first_revision` > 0),
  `checked_revision` bigint(20) NOT NULL,
  `assignee_id` binary(16) DEFAULT NULL,
  `opened_at` datetime(6) NOT NULL,
  `checked_at` datetime(6) NOT NULL,
  `resolved_at` datetime(6) DEFAULT NULL,
  PRIMARY KEY (`site_id`,`finding_id`),
  UNIQUE KEY `site_id` (`site_id`,`content_id`,`rule`,`occurrence`),
  KEY `content_id` (`content_id`,`site_id`),
  KEY `content_quality_queue` (`site_id`,`state`,`finding_id`),
  KEY `content_quality_assignee_queue` (`site_id`,`assignee_id`,`state`,`finding_id`),
  KEY `content_quality_article_queue` (`site_id`,`content_id`,`finding_id`),
  CONSTRAINT `content_quality_findings_ibfk_1` FOREIGN KEY (`content_id`, `site_id`) REFERENCES `content_items` (`content_id`, `site_id`),
  CONSTRAINT `content_quality_findings_ibfk_2` FOREIGN KEY (`site_id`, `assignee_id`) REFERENCES `site_users` (`site_id`, `user_id`),
  CONSTRAINT `CONSTRAINT_1` CHECK (`state` = 'open' and `resolved_at` is null or `state` = 'resolved' and `resolved_at` is not null),
  CONSTRAINT `CONSTRAINT_2` CHECK (`checked_revision` >= `first_revision`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `content_quality_pending` (
  `site_id` binary(16) NOT NULL,
  `content_id` binary(16) NOT NULL,
  `saved_revision` bigint(20) NOT NULL CHECK (`saved_revision` > 0),
  `saved_version` bigint(20) NOT NULL CHECK (`saved_version` > 0),
  `available_at` datetime(6) NOT NULL,
  `attempts` int(11) NOT NULL CHECK (`attempts` between 0 and 16),
  `lease_token` binary(16) DEFAULT NULL,
  `lease_actor` binary(16) DEFAULT NULL,
  PRIMARY KEY (`site_id`,`content_id`),
  KEY `content_id` (`content_id`,`site_id`),
  KEY `content_quality_pending_ready` (`site_id`,`available_at`,`content_id`),
  CONSTRAINT `content_quality_pending_ibfk_1` FOREIGN KEY (`content_id`, `site_id`) REFERENCES `content_items` (`content_id`, `site_id`),
  CONSTRAINT `CONSTRAINT_1` CHECK (`lease_token` is null = (`lease_actor` is null))
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `content_search_documents` (
  `content_id` binary(16) NOT NULL,
  `scope` varbinary(6) NOT NULL,
  `revision` bigint(20) NOT NULL,
  `publication_generation` bigint(20) NOT NULL,
  `terms_digest` binary(32) NOT NULL,
  `excerpt_indexed` tinyint(1) NOT NULL DEFAULT 0,
  `field_policy_version` bigint(20) NOT NULL DEFAULT 0 CHECK (`field_policy_version` >= 0),
  `field_search_text` text DEFAULT NULL,
  PRIMARY KEY (`content_id`,`scope`),
  KEY `content_id` (`content_id`,`revision`),
  CONSTRAINT `content_search_documents_ibfk_1` FOREIGN KEY (`content_id`, `revision`) REFERENCES `article_revisions` (`content_id`, `revision`) ON DELETE CASCADE,
  CONSTRAINT `content_search_documents_scope_check` CHECK (`scope` = 'draft' and `publication_generation` = 0 or `scope` = 'public' and `publication_generation` > 0)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `content_search_terms` (
  `content_id` binary(16) NOT NULL,
  `scope` varbinary(6) NOT NULL,
  `term` varbinary(256) NOT NULL,
  PRIMARY KEY (`content_id`,`scope`,`term`),
  KEY `content_search_terms_lookup_idx` (`scope`,`term`,`content_id`),
  CONSTRAINT `content_search_terms_ibfk_1` FOREIGN KEY (`content_id`, `scope`) REFERENCES `content_search_documents` (`content_id`, `scope`) ON DELETE CASCADE,
  CONSTRAINT `content_search_term_length_check` CHECK (octet_length(`term`) between 1 and 256)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `content_syndication_keys` (
  `site_id` binary(16) NOT NULL,
  `key_id` varchar(64) NOT NULL,
  `public_key` varchar(64) NOT NULL,
  PRIMARY KEY (`site_id`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `content_syndication_subscriptions` (
  `site_id` binary(16) NOT NULL,
  `content_id` binary(16) NOT NULL,
  `source_site_id` binary(16) NOT NULL,
  `source_content_id` binary(16) NOT NULL,
  `source_locale` varchar(35) NOT NULL,
  `source_public_key` varchar(64) NOT NULL,
  `state` varchar(16) NOT NULL,
  `version` bigint(20) NOT NULL CHECK (`version` > 0),
  `latest_generation` bigint(20) NOT NULL CHECK (`latest_generation` > 0),
  `accepted_generation` bigint(20) NOT NULL CHECK (`accepted_generation` > 0),
  `consented_by` binary(16) NOT NULL,
  PRIMARY KEY (`site_id`,`content_id`),
  KEY `content_id` (`content_id`,`site_id`),
  KEY `site_id` (`site_id`,`consented_by`),
  CONSTRAINT `content_syndication_subscriptions_ibfk_1` FOREIGN KEY (`content_id`, `site_id`) REFERENCES `content_items` (`content_id`, `site_id`),
  CONSTRAINT `content_syndication_subscriptions_ibfk_2` FOREIGN KEY (`site_id`, `consented_by`) REFERENCES `site_users` (`site_id`, `user_id`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `content_syndication_updates` (
  `site_id` binary(16) NOT NULL,
  `content_id` binary(16) NOT NULL,
  `source_generation` bigint(20) NOT NULL CHECK (`source_generation` > 0),
  `source_revision` bigint(20) NOT NULL CHECK (`source_revision` >= 0),
  `kind` varchar(10) NOT NULL,
  `state` varchar(16) NOT NULL,
  `payload` longtext NOT NULL,
  `fingerprint` varchar(64) NOT NULL,
  `decision_fingerprint` varchar(64) DEFAULT NULL,
  `submitted_by` binary(16) NOT NULL,
  `decided_by` binary(16) DEFAULT NULL,
  `receipt` longtext DEFAULT NULL,
  PRIMARY KEY (`site_id`,`content_id`,`source_generation`),
  KEY `site_id` (`site_id`,`submitted_by`),
  KEY `site_id_2` (`site_id`,`decided_by`),
  CONSTRAINT `content_syndication_updates_ibfk_1` FOREIGN KEY (`site_id`, `content_id`) REFERENCES `content_syndication_subscriptions` (`site_id`, `content_id`),
  CONSTRAINT `content_syndication_updates_ibfk_2` FOREIGN KEY (`site_id`, `submitted_by`) REFERENCES `site_users` (`site_id`, `user_id`),
  CONSTRAINT `content_syndication_updates_ibfk_3` FOREIGN KEY (`site_id`, `decided_by`) REFERENCES `site_users` (`site_id`, `user_id`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `content_type_archive_redirects` (
  `site_id` binary(16) NOT NULL,
  `slug` varchar(200) NOT NULL,
  `type_id` binary(16) NOT NULL,
  PRIMARY KEY (`site_id`,`slug`),
  KEY `type_id` (`type_id`,`site_id`),
  CONSTRAINT `content_type_archive_redirects_ibfk_1` FOREIGN KEY (`type_id`, `site_id`) REFERENCES `content_types` (`type_id`, `site_id`) ON DELETE CASCADE
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `content_type_archives` (
  `site_id` binary(16) NOT NULL,
  `type_id` binary(16) NOT NULL,
  `enabled` tinyint(1) NOT NULL,
  `slug` varchar(200) DEFAULT NULL,
  PRIMARY KEY (`site_id`,`type_id`),
  UNIQUE KEY `content_type_archives_slug` (`site_id`,`slug`),
  KEY `type_id` (`type_id`,`site_id`),
  CONSTRAINT `content_type_archives_ibfk_1` FOREIGN KEY (`type_id`, `site_id`) REFERENCES `content_types` (`type_id`, `site_id`) ON DELETE CASCADE,
  CONSTRAINT `CONSTRAINT_1` CHECK (`enabled` <> 0 or `slug` is null)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `content_type_settings` (
  `site_id` binary(16) NOT NULL,
  `type_id` binary(16) NOT NULL,
  `version` bigint(20) NOT NULL CHECK (`version` > 0),
  `settings` longtext NOT NULL CHECK (json_valid(`settings`)),
  PRIMARY KEY (`site_id`,`type_id`),
  KEY `type_id` (`type_id`,`site_id`),
  CONSTRAINT `content_type_settings_ibfk_1` FOREIGN KEY (`type_id`, `site_id`) REFERENCES `content_types` (`type_id`, `site_id`) ON DELETE CASCADE
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `content_types` (
  `type_id` binary(16) NOT NULL,
  `site_id` binary(16) NOT NULL,
  `namespace` varbinary(64) NOT NULL,
  `api_key` varbinary(64) NOT NULL,
  `label` varchar(255) NOT NULL,
  `active_schema_version` bigint(20) NOT NULL CHECK (`active_schema_version` > 0),
  `provisioning_state` varchar(16) NOT NULL CHECK (`provisioning_state` in ('pending','active','failed')),
  PRIMARY KEY (`type_id`),
  UNIQUE KEY `site_id` (`site_id`,`namespace`,`api_key`),
  UNIQUE KEY `type_id` (`type_id`,`site_id`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `dependency_generations` (
  `site_id` binary(16) NOT NULL,
  `scope` varbinary(64) NOT NULL,
  `scope_key` varbinary(128) NOT NULL,
  `generation` bigint(20) NOT NULL CHECK (`generation` > 0),
  PRIMARY KEY (`site_id`,`scope`,`scope_key`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `discussion_comments` (
  `site_id` binary(16) NOT NULL,
  `content_id` binary(16) NOT NULL,
  `comment_id` binary(16) NOT NULL,
  `parent_id` binary(16) DEFAULT NULL,
  `status` varbinary(16) NOT NULL CHECK (`status` in ('approved','pending','trash','spam','post_trashed')),
  `kind` varbinary(16) NOT NULL CHECK (`kind` in ('comment','pingback','trackback')),
  `author_name` text NOT NULL,
  `body` longtext NOT NULL,
  `created_at` datetime(6) NOT NULL,
  `version` bigint(20) NOT NULL CHECK (`version` > 0),
  `locally_moderated` tinyint(1) NOT NULL DEFAULT 0,
  `source_key` varbinary(128) DEFAULT NULL,
  `source_post_id` bigint(20) DEFAULT NULL,
  `source_comment_id` bigint(20) DEFAULT NULL,
  `source_fingerprint` binary(32) DEFAULT NULL,
  PRIMARY KEY (`site_id`,`content_id`,`comment_id`),
  UNIQUE KEY `site_id` (`site_id`,`source_key`,`source_comment_id`),
  KEY `content_id` (`content_id`,`site_id`),
  KEY `site_id_2` (`site_id`,`content_id`,`parent_id`),
  KEY `site_id_3` (`site_id`,`source_key`,`source_post_id`),
  KEY `discussion_comments_list` (`site_id`,`content_id`,`created_at`,`comment_id`),
  KEY `discussion_comments_status_list` (`site_id`,`content_id`,`status`,`created_at`,`comment_id`),
  CONSTRAINT `discussion_comments_ibfk_1` FOREIGN KEY (`content_id`, `site_id`) REFERENCES `content_items` (`content_id`, `site_id`),
  CONSTRAINT `discussion_comments_ibfk_2` FOREIGN KEY (`site_id`, `content_id`, `parent_id`) REFERENCES `discussion_comments` (`site_id`, `content_id`, `comment_id`),
  CONSTRAINT `discussion_comments_ibfk_3` FOREIGN KEY (`site_id`, `source_key`, `source_post_id`) REFERENCES `wordpress_import_items` (`site_id`, `source_key`, `external_id`),
  CONSTRAINT `CONSTRAINT_1` CHECK (`parent_id` is null or `parent_id` <> `comment_id`),
  CONSTRAINT `CONSTRAINT_2` CHECK (`source_key` is null and `source_post_id` is null and `source_comment_id` is null and `source_fingerprint` is null or `source_key` is not null and `source_post_id` is not null and `source_post_id` > 0 and `source_comment_id` is not null and `source_comment_id` > 0 and `source_fingerprint` is not null)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `discussion_moderation_audit` (
  `site_id` binary(16) NOT NULL,
  `content_id` binary(16) NOT NULL,
  `comment_id` binary(16) NOT NULL,
  `version` bigint(20) NOT NULL CHECK (`version` > 1),
  `actor_id` binary(16) NOT NULL,
  `previous_status` varbinary(16) NOT NULL CHECK (`previous_status` in ('approved','pending','trash','spam','post_trashed')),
  `status` varbinary(16) NOT NULL CHECK (`status` in ('approved','pending','trash','spam')),
  `created_at` datetime(6) NOT NULL,
  PRIMARY KEY (`site_id`,`content_id`,`comment_id`,`version`),
  CONSTRAINT `discussion_moderation_audit_ibfk_1` FOREIGN KEY (`site_id`, `content_id`, `comment_id`) REFERENCES `discussion_comments` (`site_id`, `content_id`, `comment_id`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `discussion_policies` (
  `site_id` binary(16) NOT NULL,
  `content_id` binary(16) NOT NULL,
  `comments_open` tinyint(1) NOT NULL,
  `version` bigint(20) NOT NULL DEFAULT 1 CHECK (`version` > 0),
  `editorial_override` tinyint(1) NOT NULL DEFAULT 0,
  PRIMARY KEY (`site_id`,`content_id`),
  KEY `content_id` (`content_id`,`site_id`),
  CONSTRAINT `discussion_policies_ibfk_1` FOREIGN KEY (`content_id`, `site_id`) REFERENCES `content_items` (`content_id`, `site_id`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `discussion_policy_audit` (
  `site_id` binary(16) NOT NULL,
  `content_id` binary(16) NOT NULL,
  `version` bigint(20) NOT NULL CHECK (`version` > 0),
  `actor_id` binary(16) NOT NULL,
  `previous_comments_open` tinyint(1) NOT NULL,
  `comments_open` tinyint(1) NOT NULL,
  `created_at` datetime(6) NOT NULL,
  PRIMARY KEY (`site_id`,`content_id`,`version`),
  CONSTRAINT `discussion_policy_audit_ibfk_1` FOREIGN KEY (`site_id`, `content_id`) REFERENCES `discussion_policies` (`site_id`, `content_id`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `discussion_submission_limits` (
  `site_id` binary(16) NOT NULL,
  `window_start` bigint(20) NOT NULL,
  `bucket_key` binary(32) NOT NULL,
  `bucket_counts` varbinary(4096) NOT NULL CHECK (octet_length(`bucket_counts`) = 4096),
  `total` int(11) NOT NULL CHECK (`total` >= 0 and `total` <= 100000),
  `client_limit` smallint(6) NOT NULL DEFAULT 5 CHECK (`client_limit` between 1 and 255),
  `site_limit` int(11) NOT NULL DEFAULT 120,
  `policy_version` bigint(20) NOT NULL DEFAULT 0 CHECK (`policy_version` >= 0),
  PRIMARY KEY (`site_id`),
  CONSTRAINT `CONSTRAINT_1` CHECK (`site_limit` >= `client_limit` and `site_limit` <= 100000)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `discussion_submission_receipts` (
  `site_id` binary(16) NOT NULL,
  `request_id` binary(16) NOT NULL,
  `content_id` binary(16) NOT NULL,
  `comment_id` binary(16) NOT NULL,
  `payload_hash` binary(32) NOT NULL,
  PRIMARY KEY (`site_id`,`request_id`),
  UNIQUE KEY `site_id` (`site_id`,`content_id`,`payload_hash`),
  UNIQUE KEY `site_id_2` (`site_id`,`content_id`,`comment_id`),
  CONSTRAINT `discussion_submission_receipts_ibfk_1` FOREIGN KEY (`site_id`, `content_id`, `comment_id`) REFERENCES `discussion_comments` (`site_id`, `content_id`, `comment_id`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `documentation_import_editions` (
  `site_id` binary(16) NOT NULL,
  `software_release` varchar(32) NOT NULL,
  `topic_id` varchar(96) NOT NULL,
  `locale` varchar(35) NOT NULL,
  `content_id` binary(16) NOT NULL,
  `docs_revision` bigint(20) NOT NULL CHECK (`docs_revision` > 0),
  `facts_digest` varchar(64) NOT NULL,
  `source_document` longtext DEFAULT NULL,
  `override_paths` longtext DEFAULT NULL,
  `purged` tinyint(1) NOT NULL DEFAULT 0,
  PRIMARY KEY (`site_id`,`software_release`,`topic_id`,`locale`),
  UNIQUE KEY `site_id` (`site_id`,`content_id`),
  CONSTRAINT `documentation_import_editions_ibfk_1` FOREIGN KEY (`site_id`, `software_release`) REFERENCES `documentation_import_releases` (`site_id`, `software_release`),
  CONSTRAINT `CONSTRAINT_1` CHECK (`purged` <> 0 and `source_document` is null and `override_paths` is null or `purged` = 0 and `source_document` is not null and `override_paths` is not null)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `documentation_import_receipts` (
  `site_id` binary(16) NOT NULL,
  `request_id` binary(16) NOT NULL,
  `fingerprint` varchar(64) NOT NULL,
  `actor_id` binary(16) NOT NULL,
  `receipt` longtext NOT NULL,
  PRIMARY KEY (`site_id`,`request_id`),
  KEY `site_id` (`site_id`,`actor_id`),
  CONSTRAINT `documentation_import_receipts_ibfk_1` FOREIGN KEY (`site_id`, `actor_id`) REFERENCES `site_users` (`site_id`, `user_id`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `documentation_import_releases` (
  `site_id` binary(16) NOT NULL,
  `software_release` varchar(32) NOT NULL,
  `type_id` binary(16) NOT NULL,
  `docs_revision` bigint(20) NOT NULL CHECK (`docs_revision` > 0),
  `bundle_digest` varchar(64) NOT NULL,
  `source_commit` varchar(40) NOT NULL,
  `generation` bigint(20) NOT NULL CHECK (`generation` > 0),
  PRIMARY KEY (`site_id`,`software_release`),
  KEY `type_id` (`type_id`,`site_id`),
  CONSTRAINT `documentation_import_releases_ibfk_1` FOREIGN KEY (`type_id`, `site_id`) REFERENCES `content_types` (`type_id`, `site_id`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `download_account_usage` (
  `site_id` binary(16) NOT NULL,
  `package_id` binary(16) NOT NULL,
  `account_id` binary(16) NOT NULL,
  `downloads_used` bigint(20) NOT NULL DEFAULT 0 CHECK (`downloads_used` >= 0),
  PRIMARY KEY (`site_id`,`package_id`,`account_id`),
  KEY `site_id` (`site_id`,`account_id`),
  CONSTRAINT `download_account_usage_ibfk_1` FOREIGN KEY (`site_id`, `package_id`) REFERENCES `download_packages` (`site_id`, `package_id`),
  CONSTRAINT `download_account_usage_ibfk_2` FOREIGN KEY (`site_id`, `account_id`) REFERENCES `site_users` (`site_id`, `user_id`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `download_audit` (
  `site_id` binary(16) NOT NULL,
  `audit_id` binary(16) NOT NULL,
  `package_id` binary(16) NOT NULL,
  `grant_id` binary(16) DEFAULT NULL,
  `event_name` varchar(24) NOT NULL,
  `range_requested` tinyint(1) NOT NULL,
  `status_code` int(11) DEFAULT NULL,
  `bytes_written` bigint(20) DEFAULT NULL,
  `occurred_at` datetime(6) NOT NULL,
  PRIMARY KEY (`site_id`,`audit_id`),
  KEY `site_id` (`site_id`,`package_id`),
  KEY `site_id_2` (`site_id`,`grant_id`),
  KEY `download_audit_package_time_idx` (`package_id`,`site_id`,`occurred_at`),
  KEY `download_audit_site_time_idx` (`site_id`,`occurred_at`,`audit_id`),
  CONSTRAINT `download_audit_ibfk_1` FOREIGN KEY (`site_id`, `package_id`) REFERENCES `download_packages` (`site_id`, `package_id`),
  CONSTRAINT `download_audit_ibfk_2` FOREIGN KEY (`site_id`, `grant_id`) REFERENCES `download_grants` (`site_id`, `grant_id`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `download_grants` (
  `site_id` binary(16) NOT NULL,
  `grant_id` binary(16) NOT NULL,
  `package_id` binary(16) NOT NULL,
  `version_id` binary(16) NOT NULL,
  `generation` bigint(20) NOT NULL CHECK (`generation` > 0),
  `request_digest` char(64) NOT NULL,
  `token_digest` char(64) NOT NULL,
  `expires_at` datetime(6) NOT NULL,
  `revoked` tinyint(1) NOT NULL,
  `download_limit` bigint(20) NOT NULL DEFAULT 0,
  `downloads_used` bigint(20) NOT NULL DEFAULT 0,
  `account_id` binary(16) DEFAULT NULL,
  PRIMARY KEY (`site_id`,`grant_id`),
  UNIQUE KEY `site_id` (`site_id`,`package_id`,`request_digest`),
  UNIQUE KEY `download_grants_terms_scope` (`site_id`,`package_id`,`grant_id`),
  KEY `site_id_2` (`site_id`,`package_id`,`version_id`),
  KEY `download_grant_account_fk` (`site_id`,`account_id`),
  CONSTRAINT `download_grant_account_fk` FOREIGN KEY (`site_id`, `account_id`) REFERENCES `site_users` (`site_id`, `user_id`),
  CONSTRAINT `download_grants_ibfk_1` FOREIGN KEY (`site_id`, `package_id`, `version_id`) REFERENCES `download_package_files` (`site_id`, `package_id`, `version_id`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `download_package_files` (
  `site_id` binary(16) NOT NULL,
  `package_id` binary(16) NOT NULL,
  `version_id` binary(16) NOT NULL,
  `notes` varchar(4096) NOT NULL DEFAULT '' CHECK (octet_length(`notes`) <= 4096),
  `notes_revision` bigint(20) NOT NULL DEFAULT 0 CHECK (`notes_revision` >= 0),
  PRIMARY KEY (`site_id`,`package_id`,`version_id`),
  KEY `site_id` (`site_id`,`version_id`),
  CONSTRAINT `download_package_files_ibfk_1` FOREIGN KEY (`site_id`, `package_id`) REFERENCES `download_packages` (`site_id`, `package_id`),
  CONSTRAINT `download_package_files_ibfk_2` FOREIGN KEY (`site_id`, `version_id`) REFERENCES `private_file_versions` (`site_id`, `version_id`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `download_package_passwords` (
  `site_id` binary(16) NOT NULL,
  `package_id` binary(16) NOT NULL,
  `version` bigint(20) NOT NULL CHECK (`version` > 0),
  `verifier` varchar(255) DEFAULT NULL,
  `signing_key` varbinary(32) DEFAULT NULL,
  PRIMARY KEY (`site_id`,`package_id`),
  CONSTRAINT `download_package_passwords_ibfk_1` FOREIGN KEY (`site_id`, `package_id`) REFERENCES `download_packages` (`site_id`, `package_id`),
  CONSTRAINT `CONSTRAINT_1` CHECK (`verifier` is null and `signing_key` is null or `verifier` is not null and `signing_key` is not null and octet_length(`signing_key`) = 32)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `download_package_terms` (
  `site_id` binary(16) NOT NULL,
  `package_id` binary(16) NOT NULL,
  `version` bigint(20) NOT NULL CHECK (`version` > 0),
  `terms_text` text NOT NULL CHECK (octet_length(`terms_text`) <= 16384),
  PRIMARY KEY (`site_id`,`package_id`,`version`),
  CONSTRAINT `download_package_terms_ibfk_1` FOREIGN KEY (`site_id`, `package_id`) REFERENCES `download_packages` (`site_id`, `package_id`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `download_packages` (
  `site_id` binary(16) NOT NULL,
  `package_id` binary(16) NOT NULL,
  `label` varchar(255) NOT NULL,
  `content_id` binary(16) DEFAULT NULL,
  `publication_generation` bigint(20) DEFAULT NULL,
  `expires_at` datetime(6) DEFAULT NULL,
  `generation` bigint(20) NOT NULL CHECK (`generation` > 0),
  `grant_quota` bigint(20) NOT NULL CHECK (`grant_quota` >= 0),
  `grants_issued` bigint(20) NOT NULL CHECK (`grants_issued` >= 0),
  `revoked` tinyint(1) NOT NULL,
  `terms_version` bigint(20) NOT NULL DEFAULT 0 CHECK (`terms_version` >= 0),
  `terms_required` tinyint(1) NOT NULL DEFAULT 0,
  `download_limit` bigint(20) NOT NULL DEFAULT 0,
  `account_download_limit` bigint(20) NOT NULL DEFAULT 0,
  `revision` bigint(20) NOT NULL DEFAULT 1 CHECK (`revision` > 0),
  PRIMARY KEY (`site_id`,`package_id`),
  KEY `content_id` (`content_id`,`site_id`),
  CONSTRAINT `download_packages_ibfk_1` FOREIGN KEY (`content_id`, `site_id`) REFERENCES `content_items` (`content_id`, `site_id`),
  CONSTRAINT `CONSTRAINT_1` CHECK (`content_id` is null and `publication_generation` is null or `content_id` is not null and `publication_generation` is not null and `publication_generation` > 0)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `download_terms_acceptances` (
  `site_id` binary(16) NOT NULL,
  `package_id` binary(16) NOT NULL,
  `grant_id` binary(16) NOT NULL,
  `version` bigint(20) NOT NULL CHECK (`version` > 0),
  `accepted_at` datetime(6) NOT NULL,
  PRIMARY KEY (`site_id`,`package_id`,`version`,`grant_id`),
  KEY `site_id` (`site_id`,`package_id`,`grant_id`),
  CONSTRAINT `download_terms_acceptances_ibfk_1` FOREIGN KEY (`site_id`, `package_id`, `grant_id`) REFERENCES `download_grants` (`site_id`, `package_id`, `grant_id`),
  CONSTRAINT `download_terms_acceptances_ibfk_2` FOREIGN KEY (`site_id`, `package_id`, `version`) REFERENCES `download_package_terms` (`site_id`, `package_id`, `version`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `editorial_campaign_members` (
  `site_id` binary(16) NOT NULL,
  `campaign_id` binary(16) NOT NULL,
  `content_id` binary(16) NOT NULL,
  `locale` varchar(35) NOT NULL,
  `title` varchar(1024) NOT NULL,
  `intent` longtext NOT NULL,
  PRIMARY KEY (`site_id`,`campaign_id`,`content_id`),
  KEY `content_id` (`content_id`,`site_id`),
  CONSTRAINT `editorial_campaign_members_ibfk_1` FOREIGN KEY (`site_id`, `campaign_id`) REFERENCES `editorial_campaigns` (`site_id`, `campaign_id`) ON DELETE CASCADE,
  CONSTRAINT `editorial_campaign_members_ibfk_2` FOREIGN KEY (`content_id`, `site_id`) REFERENCES `content_items` (`content_id`, `site_id`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `editorial_campaigns` (
  `site_id` binary(16) NOT NULL,
  `campaign_id` binary(16) NOT NULL,
  `host_id` binary(16) NOT NULL,
  `proposer_id` binary(16) NOT NULL,
  `title` varchar(255) NOT NULL,
  `fingerprint` varchar(64) NOT NULL,
  `proposed_at` datetime(6) NOT NULL,
  `publisher_id` binary(16) DEFAULT NULL,
  `authorized_at` datetime(6) DEFAULT NULL,
  `receipt` longtext DEFAULT NULL,
  PRIMARY KEY (`site_id`,`campaign_id`),
  KEY `site_id` (`site_id`,`proposer_id`),
  KEY `site_id_2` (`site_id`,`publisher_id`),
  CONSTRAINT `editorial_campaigns_ibfk_1` FOREIGN KEY (`site_id`, `proposer_id`) REFERENCES `site_users` (`site_id`, `user_id`),
  CONSTRAINT `editorial_campaigns_ibfk_2` FOREIGN KEY (`site_id`, `publisher_id`) REFERENCES `site_users` (`site_id`, `user_id`),
  CONSTRAINT `CONSTRAINT_1` CHECK (`publisher_id` is null and `authorized_at` is null and `receipt` is null or `publisher_id` is not null and `authorized_at` is not null and `receipt` is not null)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `editorial_mcp_connections` (
  `site_id` binary(16) NOT NULL,
  `actor_id` binary(16) NOT NULL,
  `content_id` binary(16) NOT NULL,
  `connection_id` binary(16) NOT NULL,
  `token_digest` binary(32) NOT NULL CHECK (octet_length(`token_digest`) = 32),
  `session_digest` binary(32) NOT NULL CHECK (octet_length(`session_digest`) = 32),
  `content_version` bigint(20) NOT NULL CHECK (`content_version` > 0),
  `draft_revision` bigint(20) NOT NULL CHECK (`draft_revision` > 0),
  `share_text` tinyint(1) NOT NULL,
  `share_seo` tinyint(1) NOT NULL,
  `share_media` tinyint(1) NOT NULL,
  `expires_at` datetime(6) NOT NULL,
  `proposal` text DEFAULT NULL,
  `share_artwork` tinyint(1) NOT NULL DEFAULT 0,
  `artwork_decision` varchar(9) NOT NULL DEFAULT '',
  PRIMARY KEY (`site_id`,`actor_id`,`content_id`),
  UNIQUE KEY `connection_id` (`connection_id`),
  UNIQUE KEY `site_id` (`site_id`,`token_digest`),
  KEY `content_id` (`content_id`,`site_id`),
  KEY `editorial_mcp_expiry` (`site_id`,`expires_at`,`connection_id`),
  CONSTRAINT `editorial_mcp_connections_ibfk_1` FOREIGN KEY (`site_id`, `actor_id`) REFERENCES `site_users` (`site_id`, `user_id`) ON DELETE CASCADE,
  CONSTRAINT `editorial_mcp_connections_ibfk_2` FOREIGN KEY (`content_id`, `site_id`) REFERENCES `content_items` (`content_id`, `site_id`) ON DELETE CASCADE,
  CONSTRAINT `editorial_mcp_scope` CHECK (`share_text` <> 0 or `share_seo` <> 0 or `share_media` <> 0 or `share_artwork` <> 0),
  CONSTRAINT `editorial_mcp_artwork_decision` CHECK (`artwork_decision` = '' or `share_artwork` <> 0 and `proposal` is not null and `artwork_decision` in ('approved','dismissed'))
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `editorial_review_comments` (
  `comment_id` binary(16) NOT NULL,
  `site_id` binary(16) NOT NULL,
  `review_id` binary(16) NOT NULL,
  `request_id` binary(16) NOT NULL,
  `author_id` binary(16) NOT NULL,
  `body` text NOT NULL CHECK (octet_length(`body`) between 1 and 4000),
  `created_at` datetime(6) NOT NULL,
  PRIMARY KEY (`comment_id`),
  UNIQUE KEY `site_id` (`site_id`,`request_id`),
  KEY `site_id_2` (`site_id`,`author_id`),
  KEY `editorial_review_comment_page` (`site_id`,`review_id`,`comment_id`),
  CONSTRAINT `editorial_review_comments_ibfk_1` FOREIGN KEY (`site_id`, `review_id`) REFERENCES `editorial_reviews` (`site_id`, `review_id`),
  CONSTRAINT `editorial_review_comments_ibfk_2` FOREIGN KEY (`site_id`, `author_id`) REFERENCES `site_users` (`site_id`, `user_id`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `editorial_reviews` (
  `review_id` binary(16) NOT NULL,
  `site_id` binary(16) NOT NULL,
  `content_id` binary(16) NOT NULL,
  `revision` bigint(20) NOT NULL CHECK (`revision` > 0),
  `requester_id` binary(16) NOT NULL,
  `reviewer_id` binary(16) DEFAULT NULL,
  `state` varchar(20) NOT NULL,
  `version` bigint(20) NOT NULL,
  `request_note` text NOT NULL CHECK (octet_length(`request_note`) <= 4000),
  `decision_note` text NOT NULL CHECK (octet_length(`decision_note`) <= 4000),
  `requested_at` datetime(6) NOT NULL,
  `decided_by` binary(16) DEFAULT NULL,
  `decided_at` datetime(6) DEFAULT NULL,
  PRIMARY KEY (`review_id`),
  UNIQUE KEY `site_id` (`site_id`,`content_id`,`revision`),
  UNIQUE KEY `editorial_review_site_queue` (`site_id`,`review_id`),
  KEY `content_id` (`content_id`,`site_id`),
  KEY `content_id_2` (`content_id`,`revision`),
  KEY `site_id_2` (`site_id`,`requester_id`),
  KEY `site_id_3` (`site_id`,`decided_by`),
  KEY `editorial_review_content_queue` (`site_id`,`content_id`,`review_id`),
  KEY `editorial_review_state_queue` (`site_id`,`state`,`review_id`),
  KEY `editorial_review_assigned_queue` (`site_id`,`reviewer_id`,`review_id`),
  CONSTRAINT `editorial_reviews_ibfk_1` FOREIGN KEY (`content_id`, `site_id`) REFERENCES `content_items` (`content_id`, `site_id`),
  CONSTRAINT `editorial_reviews_ibfk_2` FOREIGN KEY (`content_id`, `revision`) REFERENCES `article_revisions` (`content_id`, `revision`),
  CONSTRAINT `editorial_reviews_ibfk_3` FOREIGN KEY (`site_id`, `requester_id`) REFERENCES `site_users` (`site_id`, `user_id`),
  CONSTRAINT `editorial_reviews_ibfk_4` FOREIGN KEY (`site_id`, `reviewer_id`) REFERENCES `site_users` (`site_id`, `user_id`),
  CONSTRAINT `editorial_reviews_ibfk_5` FOREIGN KEY (`site_id`, `decided_by`) REFERENCES `site_users` (`site_id`, `user_id`),
  CONSTRAINT `CONSTRAINT_1` CHECK (`reviewer_id` is null or `reviewer_id` <> `requester_id`),
  CONSTRAINT `CONSTRAINT_2` CHECK (`decided_by` is null or `decided_by` <> `requester_id` and (`reviewer_id` is null or `decided_by` = `reviewer_id`)),
  CONSTRAINT `CONSTRAINT_3` CHECK (`state` = 'pending' and `version` = 1 and `decided_by` is null and `decided_at` is null and `decision_note` = '' or `state` in ('approved','changes_requested') and `version` = 2 and `decided_by` is not null and `decided_at` is not null)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `editorial_writing_guides` (
  `site_id` binary(16) NOT NULL,
  `locale` varbinary(35) NOT NULL,
  `instructions` text NOT NULL CHECK (octet_length(`instructions`) <= 4096),
  `version` bigint(20) NOT NULL CHECK (`version` > 0),
  PRIMARY KEY (`site_id`,`locale`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `federated_attempts` (
  `site_id` binary(16) NOT NULL,
  `attempt_digest` binary(32) NOT NULL,
  `expires_at` datetime(6) NOT NULL,
  PRIMARY KEY (`site_id`,`attempt_digest`),
  KEY `federated_attempt_expiry` (`site_id`,`expires_at`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_uca1400_ai_ci;

CREATE TABLE `federated_identities` (
  `site_id` binary(16) NOT NULL,
  `user_id` binary(16) NOT NULL,
  `identity_digest` varbinary(32) NOT NULL CHECK (octet_length(`identity_digest`) = 32),
  PRIMARY KEY (`site_id`,`identity_digest`),
  UNIQUE KEY `site_id` (`site_id`,`user_id`),
  CONSTRAINT `federated_identities_ibfk_1` FOREIGN KEY (`site_id`, `user_id`) REFERENCES `site_users` (`site_id`, `user_id`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `form_notification_actions` (
  `site_id` binary(16) NOT NULL,
  `action_key` varbinary(63) NOT NULL,
  `version` bigint(20) NOT NULL CHECK (`version` > 0),
  `sender` varchar(254) CHARACTER SET ascii COLLATE ascii_general_ci NOT NULL,
  `recipient` varchar(254) CHARACTER SET ascii COLLATE ascii_general_ci NOT NULL,
  `subject` text NOT NULL,
  PRIMARY KEY (`site_id`,`action_key`,`version`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `form_submissions` (
  `site_id` binary(16) NOT NULL,
  `form_key` varbinary(63) NOT NULL,
  `submission_id` binary(16) NOT NULL,
  `form_version` bigint(20) NOT NULL CHECK (`form_version` > 0),
  `type_id` binary(16) NOT NULL,
  `schema_version` bigint(20) NOT NULL,
  `fields` longtext CHARACTER SET utf8mb4 COLLATE utf8mb4_bin NOT NULL CHECK (json_valid(`fields`)),
  `fingerprint` varbinary(64) NOT NULL,
  `created_at` datetime(6) NOT NULL,
  `submission_locale` varbinary(35) NOT NULL DEFAULT '',
  `promoted_content_id` binary(16) DEFAULT NULL,
  PRIMARY KEY (`site_id`,`form_key`,`submission_id`),
  UNIQUE KEY `form_receipt_promoted_content_unique` (`promoted_content_id`),
  KEY `type_id` (`type_id`,`schema_version`),
  KEY `form_receipt_promoted_site_idx` (`promoted_content_id`,`site_id`),
  KEY `form_receipt_locale_idx` (`site_id`,`submission_locale`,`form_key`,`submission_id`),
  CONSTRAINT `form_receipt_promoted_content_fk` FOREIGN KEY (`promoted_content_id`, `site_id`) REFERENCES `content_items` (`content_id`, `site_id`),
  CONSTRAINT `form_submissions_ibfk_1` FOREIGN KEY (`site_id`, `form_key`) REFERENCES `public_forms` (`site_id`, `form_key`),
  CONSTRAINT `form_submissions_ibfk_2` FOREIGN KEY (`type_id`, `schema_version`) REFERENCES `schema_versions` (`type_id`, `schema_version`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_uca1400_ai_ci;

CREATE TABLE `hybrid_type_upgrades` (
  `type_id` binary(16) NOT NULL,
  `last_content_id` binary(16) DEFAULT NULL,
  `last_revision` bigint(20) NOT NULL DEFAULT 0,
  `definitions_done` tinyint(1) NOT NULL DEFAULT 0,
  `original_definition` longtext DEFAULT NULL CHECK (json_valid(`original_definition`)),
  `completed_at` datetime(6) DEFAULT NULL,
  PRIMARY KEY (`type_id`),
  CONSTRAINT `hybrid_type_upgrades_ibfk_1` FOREIGN KEY (`type_id`) REFERENCES `content_types` (`type_id`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `image_description_terms` (
  `site_id` binary(16) NOT NULL,
  `version_id` binary(16) NOT NULL,
  `term` varbinary(2048) NOT NULL CHECK (octet_length(`term`) > 0),
  PRIMARY KEY (`site_id`,`version_id`,`term`),
  KEY `image_description_terms_lookup_idx` (`site_id`,`term`,`version_id`),
  CONSTRAINT `image_description_terms_ibfk_1` FOREIGN KEY (`site_id`, `version_id`) REFERENCES `image_descriptions` (`site_id`, `version_id`) ON DELETE CASCADE
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `image_descriptions` (
  `site_id` binary(16) NOT NULL,
  `version_id` binary(16) NOT NULL,
  `description` text NOT NULL CHECK (octet_length(`description`) <= 1024),
  `revision` bigint(20) NOT NULL CHECK (`revision` > 0),
  PRIMARY KEY (`site_id`,`version_id`),
  CONSTRAINT `image_descriptions_ibfk_1` FOREIGN KEY (`site_id`, `version_id`) REFERENCES `private_file_versions` (`site_id`, `version_id`) ON DELETE CASCADE
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `image_job_daily_limits` (
  `site_id` binary(16) NOT NULL,
  `day_utc` char(10) NOT NULL,
  `jobs_created` bigint(20) NOT NULL CHECK (`jobs_created` between 0 and 1000),
  PRIMARY KEY (`site_id`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `image_jobs` (
  `site_id` binary(16) NOT NULL,
  `job_id` binary(16) NOT NULL,
  `actor_id` binary(16) NOT NULL,
  `fingerprint` char(64) NOT NULL,
  `provider_fingerprint` char(64) NOT NULL,
  `model` varchar(200) NOT NULL,
  `prompt` text NOT NULL,
  `provider_id` varchar(128) NOT NULL,
  `state` varchar(20) NOT NULL CHECK (`state` in ('queued','leased','submitting','running','cancel_requested','completed','failed','cancelled','uncertain')),
  `outcome_code` varchar(64) NOT NULL,
  `created_at` datetime(6) NOT NULL,
  `updated_at` datetime(6) NOT NULL,
  `available_at` datetime(6) NOT NULL,
  `lease_owner` binary(16) DEFAULT NULL,
  `lease_token` binary(16) DEFAULT NULL,
  `version_id` binary(16) DEFAULT NULL,
  PRIMARY KEY (`site_id`,`job_id`),
  KEY `site_id` (`site_id`,`actor_id`),
  KEY `site_id_2` (`site_id`,`version_id`),
  KEY `image_jobs_ready` (`site_id`,`provider_fingerprint`,`state`,`available_at`,`job_id`),
  KEY `image_jobs_newest` (`site_id`,`created_at`,`job_id`),
  CONSTRAINT `image_jobs_ibfk_1` FOREIGN KEY (`site_id`, `actor_id`) REFERENCES `site_users` (`site_id`, `user_id`),
  CONSTRAINT `image_jobs_ibfk_2` FOREIGN KEY (`site_id`, `version_id`) REFERENCES `private_file_versions` (`site_id`, `version_id`),
  CONSTRAINT `CONSTRAINT_1` CHECK (`state` = 'completed' = (`version_id` is not null)),
  CONSTRAINT `CONSTRAINT_2` CHECK (`lease_owner` is null = (`lease_token` is null))
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `import_jobs` (
  `site_id` binary(16) NOT NULL,
  `job_id` binary(16) NOT NULL,
  `kind` varchar(16) NOT NULL CHECK (`kind` = 'wordpress'),
  `state` varchar(16) NOT NULL CHECK (`state` in ('queued','running','stopping','stopped','completed','failed','discarded')),
  `phase` varchar(16) NOT NULL CHECK (`phase` in ('waiting','unpacking','importing')),
  `actor_id` binary(16) NOT NULL,
  `host_id` binary(16) NOT NULL,
  `publish` tinyint(1) NOT NULL,
  `path_templates` tinyint(1) NOT NULL,
  `has_uploads` tinyint(1) NOT NULL,
  `source_name` varchar(255) NOT NULL,
  `items_total` bigint(20) NOT NULL CHECK (`items_total` >= 0),
  `items_done` bigint(20) NOT NULL CHECK (`items_done` >= 0),
  `attempts` int(11) NOT NULL CHECK (`attempts` >= 0),
  `problem` varchar(1024) NOT NULL,
  `report` mediumtext DEFAULT NULL,
  `lease_owner` binary(16) DEFAULT NULL,
  `lease_expires_at` datetime(6) DEFAULT NULL,
  `created_at` datetime(6) NOT NULL,
  `started_at` datetime(6) DEFAULT NULL,
  `updated_at` datetime(6) NOT NULL,
  `finished_at` datetime(6) DEFAULT NULL,
  PRIMARY KEY (`site_id`,`job_id`),
  KEY `import_jobs_recent_idx` (`site_id`,`created_at`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `mail_attempts` (
  `site_id` binary(16) NOT NULL,
  `mail_id` binary(16) NOT NULL,
  `attempt` int(11) NOT NULL CHECK (`attempt` > 0),
  `started_at` datetime(6) NOT NULL,
  `finished_at` datetime(6) DEFAULT NULL,
  `outcome` varchar(10) NOT NULL,
  `outcome_code` varchar(32) NOT NULL,
  `connection_key` varchar(32) DEFAULT NULL,
  `provider` varchar(8) CHARACTER SET ascii COLLATE ascii_bin DEFAULT NULL,
  `provider_receipt` varchar(256) CHARACTER SET ascii COLLATE ascii_bin DEFAULT NULL,
  `postmark_generation` bigint(20) DEFAULT NULL,
  `postmark_server_id` bigint(20) DEFAULT NULL,
  `postmark_stream` varchar(80) CHARACTER SET ascii COLLATE ascii_bin DEFAULT NULL,
  `postmark_recipient_digest` char(64) CHARACTER SET ascii COLLATE ascii_bin DEFAULT NULL,
  PRIMARY KEY (`site_id`,`mail_id`,`attempt`),
  KEY `mail_attempt_receipt` (`site_id`,`provider`,`provider_receipt`),
  CONSTRAINT `mail_attempts_ibfk_1` FOREIGN KEY (`site_id`, `mail_id`) REFERENCES `mail_intents` (`site_id`, `mail_id`),
  CONSTRAINT `postmark_attempt_binding` CHECK (`postmark_generation` is null and `postmark_server_id` is null and `postmark_stream` is null and `postmark_recipient_digest` is null or `postmark_generation` is not null and `postmark_generation` > 0 and `postmark_server_id` is not null and `postmark_server_id` > 0 and `postmark_stream` is not null and `postmark_stream` <> '' and `postmark_recipient_digest` is not null and `postmark_recipient_digest` <> ''),
  CONSTRAINT `mail_attempt_receipt_pair` CHECK (`provider` is null and `provider_receipt` is null or `provider` is not null and `provider` in ('ses','postmark','mailgun','sendgrid') and `provider_receipt` is not null and `provider_receipt` <> '' and `outcome` = 'accepted')
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `mail_failure_alerts` (
  `site_id` binary(16) NOT NULL,
  `mail_id` binary(16) NOT NULL,
  `mail_attempt` int(11) NOT NULL CHECK (`mail_attempt` >= 0),
  `event_id` binary(16) NOT NULL,
  `outcome` varchar(7) NOT NULL CHECK (`outcome` in ('failed','unknown')),
  `detected_at` datetime(6) NOT NULL,
  `delivery_state` varchar(9) NOT NULL CHECK (`delivery_state` in ('ready','leased','delivered')),
  `delivery_attempts` int(11) NOT NULL CHECK (`delivery_attempts` >= 0),
  `available_at` datetime(6) NOT NULL,
  `lease_token` binary(16) DEFAULT NULL,
  PRIMARY KEY (`site_id`,`mail_id`,`mail_attempt`),
  UNIQUE KEY `site_id` (`site_id`,`event_id`),
  KEY `mail_failure_alerts_due` (`site_id`,`delivery_state`,`available_at`,`event_id`),
  CONSTRAINT `mail_failure_alerts_ibfk_1` FOREIGN KEY (`site_id`, `mail_id`) REFERENCES `mail_intents` (`site_id`, `mail_id`),
  CONSTRAINT `CONSTRAINT_1` CHECK (`delivery_state` = 'leased' and `lease_token` is not null or `delivery_state` <> 'leased' and `lease_token` is null)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `mail_intents` (
  `site_id` binary(16) NOT NULL,
  `mail_id` binary(16) NOT NULL,
  `key_digest` char(64) NOT NULL,
  `fingerprint` char(64) NOT NULL,
  `sender` varchar(254) NOT NULL,
  `recipient` varchar(254) NOT NULL,
  `subject` varchar(512) NOT NULL,
  `message_body` mediumtext NOT NULL,
  `locale` varchar(35) NOT NULL,
  `template_version` varchar(64) NOT NULL,
  `initiating_action` varchar(64) NOT NULL,
  `created_at` datetime(6) NOT NULL,
  `retain_until` datetime(6) NOT NULL,
  `available_at` datetime(6) NOT NULL,
  `state` varchar(10) NOT NULL CHECK (`state` in ('queued','leased','accepted','failed','unknown')),
  `attempts` int(11) NOT NULL CHECK (`attempts` >= 0),
  `retry_base` int(11) NOT NULL,
  `lease_token` binary(16) DEFAULT NULL,
  `submission_started` tinyint(1) NOT NULL,
  `outcome_code` varchar(32) NOT NULL,
  `recipient_digest` char(64) CHARACTER SET ascii COLLATE ascii_bin DEFAULT NULL CHECK (`recipient_digest` <> ''),
  PRIMARY KEY (`site_id`,`mail_id`),
  UNIQUE KEY `site_id` (`site_id`,`key_digest`),
  KEY `mail_intents_ready` (`site_id`,`state`,`available_at`,`mail_id`),
  KEY `mail_intents_state_listing` (`state`,`site_id`,`mail_id`),
  KEY `mail_intents_recipient` (`site_id`,`recipient_digest`,`mail_id`),
  CONSTRAINT `CONSTRAINT_1` CHECK (`retry_base` >= 0 and `retry_base` <= `attempts`),
  CONSTRAINT `CONSTRAINT_2` CHECK (`state` = 'leased' and `lease_token` is not null or `state` <> 'leased' and `lease_token` is null)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `mail_reconciliations` (
  `site_id` binary(16) NOT NULL,
  `mail_id` binary(16) NOT NULL,
  `decision_id` binary(16) NOT NULL,
  `attempt` int(11) NOT NULL CHECK (`attempt` >= 0),
  `actor_id` binary(16) DEFAULT NULL,
  `resolution` varchar(8) NOT NULL CHECK (`resolution` in ('accepted','failed','resend')),
  `decided_at` datetime(6) NOT NULL,
  PRIMARY KEY (`site_id`,`mail_id`,`decision_id`),
  CONSTRAINT `mail_reconciliations_ibfk_1` FOREIGN KEY (`site_id`, `mail_id`) REFERENCES `mail_intents` (`site_id`, `mail_id`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `mail_routes` (
  `site_id` binary(16) NOT NULL,
  `version` bigint(20) NOT NULL CHECK (`version` > 0),
  `document` mediumtext NOT NULL CHECK (octet_length(`document`) between 2 and 262144),
  `updated_at` datetime(6) NOT NULL,
  `updated_by` binary(16) DEFAULT NULL,
  PRIMARY KEY (`site_id`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `mail_templates` (
  `site_id` binary(16) NOT NULL,
  `notification` varchar(64) NOT NULL,
  `locale` varchar(35) NOT NULL,
  `version` bigint(20) NOT NULL CHECK (`version` > 0),
  `subject` varchar(200) NOT NULL CHECK (`subject` <> ''),
  `body` text NOT NULL CHECK (`body` <> '' and octet_length(`body`) <= 16384),
  `updated_at` datetime(6) NOT NULL,
  `updated_by` binary(16) DEFAULT NULL,
  PRIMARY KEY (`site_id`,`notification`,`locale`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `mail_worker_reports` (
  `site_id` binary(16) NOT NULL,
  `worker_id` binary(16) NOT NULL,
  `started_at` datetime(6) NOT NULL,
  `reported_at` datetime(6) NOT NULL,
  `transport` text NOT NULL CHECK (octet_length(`transport`) between 2 and 16384),
  PRIMARY KEY (`site_id`,`worker_id`),
  KEY `mail_worker_reports_recent` (`site_id`,`reported_at`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `measurement_settings` (
  `site_id` binary(16) NOT NULL,
  `enabled` tinyint(1) NOT NULL,
  `measurement_id` varchar(34) NOT NULL,
  `settings_version` bigint(20) NOT NULL CHECK (`settings_version` > 0 and `settings_version` <= 9007199254740991),
  PRIMARY KEY (`site_id`),
  CONSTRAINT `CONSTRAINT_1` CHECK (`enabled` = 0 or `measurement_id` <> '')
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `media_rights` (
  `site_id` binary(16) NOT NULL,
  `version_id` binary(16) NOT NULL,
  `territory` varchar(6) CHARACTER SET ascii COLLATE ascii_bin NOT NULL,
  `rights_revision` bigint(20) NOT NULL CHECK (`rights_revision` > 0),
  `is_current` tinyint(1) NOT NULL,
  `creator` varchar(255) NOT NULL,
  `credit` varchar(255) NOT NULL,
  `license` varchar(255) NOT NULL,
  `source` varchar(1024) NOT NULL,
  `use_scope` varchar(1024) NOT NULL,
  `valid_from` datetime(6) DEFAULT NULL,
  `expires_at` datetime(6) DEFAULT NULL,
  `changed_by` binary(16) NOT NULL,
  `changed_at` datetime(6) NOT NULL,
  PRIMARY KEY (`site_id`,`version_id`,`territory`,`rights_revision`),
  KEY `site_id` (`site_id`,`changed_by`),
  KEY `media_rights_expiry` (`site_id`,`is_current`,`expires_at`,`version_id`,`territory`),
  KEY `media_rights_territory_expiry` (`site_id`,`is_current`,`territory`,`expires_at`,`version_id`),
  CONSTRAINT `media_rights_ibfk_1` FOREIGN KEY (`site_id`, `version_id`) REFERENCES `private_file_versions` (`site_id`, `version_id`),
  CONSTRAINT `media_rights_ibfk_2` FOREIGN KEY (`site_id`, `changed_by`) REFERENCES `site_users` (`site_id`, `user_id`),
  CONSTRAINT `CONSTRAINT_1` CHECK (`valid_from` is null or `expires_at` is null or `valid_from` < `expires_at`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `media_texts` (
  `site_id` binary(16) NOT NULL,
  `version_id` binary(16) NOT NULL,
  `locale` varchar(35) NOT NULL,
  `alt` text NOT NULL CHECK (octet_length(`alt`) <= 2048),
  `caption` text NOT NULL CHECK (octet_length(`caption`) <= 8192),
  `revision` bigint(20) NOT NULL CHECK (`revision` > 0),
  PRIMARY KEY (`site_id`,`version_id`,`locale`),
  CONSTRAINT `media_texts_ibfk_1` FOREIGN KEY (`site_id`, `version_id`) REFERENCES `private_file_versions` (`site_id`, `version_id`) ON DELETE CASCADE
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `module_projections` (
  `site_id` binary(16) NOT NULL,
  `consumer` varchar(64) NOT NULL,
  `content_id` binary(16) NOT NULL,
  `projection_version` bigint(20) NOT NULL CHECK (`projection_version` > 0),
  `publication_generation` bigint(20) NOT NULL CHECK (`publication_generation` > 0),
  `revision` bigint(20) NOT NULL CHECK (`revision` >= 0),
  `projection_data` mediumtext NOT NULL,
  PRIMARY KEY (`site_id`,`consumer`,`content_id`,`projection_version`),
  KEY `content_id` (`content_id`,`site_id`),
  CONSTRAINT `module_projections_ibfk_1` FOREIGN KEY (`content_id`, `site_id`) REFERENCES `content_items` (`content_id`, `site_id`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `module_states` (
  `package_version` varchar(29) CHARACTER SET ascii COLLATE ascii_bin NOT NULL DEFAULT '',
  `package_digest` varchar(64) CHARACTER SET ascii COLLATE ascii_bin NOT NULL DEFAULT '',
  `dependencies` text DEFAULT NULL,
  `module_id` varchar(48) CHARACTER SET ascii COLLATE ascii_bin NOT NULL,
  `enabled` tinyint(1) NOT NULL CHECK (`enabled` in (0,1)),
  `generation` bigint(20) NOT NULL DEFAULT 1 CHECK (`generation` > 0),
  PRIMARY KEY (`module_id`),
  CONSTRAINT `CONSTRAINT_1` CHECK (`package_version` = '' and `package_digest` = '' or `package_version` <> '' and char_length(`package_digest`) = 64),
  CONSTRAINT `CONSTRAINT_2` CHECK (`module_id` <> 'core.content' or `enabled` <> 0)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_uca1400_ai_ci;

CREATE TABLE `navigation_locations` (
  `site_id` binary(16) NOT NULL,
  `locale` varchar(35) NOT NULL,
  `location` varchar(64) NOT NULL,
  `menu_key` varchar(64) NOT NULL,
  PRIMARY KEY (`site_id`,`locale`,`location`),
  KEY `navigation_locations_menu` (`site_id`,`locale`,`menu_key`),
  CONSTRAINT `navigation_locations_ibfk_1` FOREIGN KEY (`site_id`, `locale`, `menu_key`) REFERENCES `navigation_menus` (`site_id`, `locale`, `menu_key`) ON DELETE CASCADE
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `navigation_menu_audit` (
  `site_id` binary(16) NOT NULL,
  `locale` varchar(35) NOT NULL,
  `menu_key` varchar(64) NOT NULL,
  `version` bigint(20) NOT NULL CHECK (`version` > 0),
  `actor_id` binary(16) NOT NULL,
  `definition` longtext NOT NULL CHECK (json_valid(`definition`)),
  `created_at` datetime(6) NOT NULL,
  PRIMARY KEY (`site_id`,`locale`,`menu_key`,`version`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `navigation_menu_targets` (
  `site_id` binary(16) NOT NULL,
  `content_id` binary(16) NOT NULL,
  `locale` varchar(35) NOT NULL,
  `menu_key` varchar(64) NOT NULL,
  PRIMARY KEY (`site_id`,`content_id`,`locale`,`menu_key`),
  UNIQUE KEY `site_id` (`site_id`,`locale`,`menu_key`,`content_id`),
  KEY `content_id` (`content_id`,`site_id`),
  CONSTRAINT `navigation_menu_targets_ibfk_1` FOREIGN KEY (`site_id`, `locale`, `menu_key`) REFERENCES `navigation_menus` (`site_id`, `locale`, `menu_key`) ON DELETE CASCADE,
  CONSTRAINT `navigation_menu_targets_ibfk_2` FOREIGN KEY (`content_id`, `site_id`) REFERENCES `content_items` (`content_id`, `site_id`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `navigation_menu_term_targets` (
  `site_id` binary(16) NOT NULL,
  `term_id` binary(16) NOT NULL,
  `locale` varchar(35) NOT NULL,
  `menu_key` varchar(64) NOT NULL,
  PRIMARY KEY (`site_id`,`term_id`,`locale`,`menu_key`),
  UNIQUE KEY `site_id` (`site_id`,`locale`,`menu_key`,`term_id`),
  CONSTRAINT `navigation_menu_term_targets_ibfk_1` FOREIGN KEY (`site_id`, `locale`, `menu_key`) REFERENCES `navigation_menus` (`site_id`, `locale`, `menu_key`) ON DELETE CASCADE,
  CONSTRAINT `navigation_menu_term_targets_ibfk_2` FOREIGN KEY (`site_id`, `term_id`) REFERENCES `taxonomy_terms` (`site_id`, `term_id`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `navigation_menus` (
  `site_id` binary(16) NOT NULL,
  `locale` varchar(35) NOT NULL,
  `menu_key` varchar(64) NOT NULL,
  `version` bigint(20) NOT NULL CHECK (`version` > 0),
  `definition` longtext NOT NULL CHECK (json_valid(`definition`)),
  `name` varchar(160) NOT NULL DEFAULT '',
  PRIMARY KEY (`site_id`,`locale`,`menu_key`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `network_directory` (
  `primary_site_id` binary(16) NOT NULL,
  `operator_id` binary(16) DEFAULT NULL,
  PRIMARY KEY (`primary_site_id`),
  KEY `primary_site_id` (`primary_site_id`,`operator_id`),
  CONSTRAINT `network_directory_ibfk_1` FOREIGN KEY (`primary_site_id`, `operator_id`) REFERENCES `site_users` (`site_id`, `user_id`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `network_provisions` (
  `primary_site_id` binary(16) NOT NULL,
  `provision_key` varchar(48) CHARACTER SET ascii COLLATE ascii_bin NOT NULL,
  `site_id` binary(16) NOT NULL,
  `completed` tinyint(1) NOT NULL DEFAULT 0,
  `destination_fingerprint` varbinary(32) DEFAULT NULL CHECK (`destination_fingerprint` is null or octet_length(`destination_fingerprint`) = 32),
  PRIMARY KEY (`primary_site_id`,`provision_key`),
  UNIQUE KEY `primary_site_id` (`primary_site_id`,`site_id`),
  UNIQUE KEY `primary_site_id_2` (`primary_site_id`,`destination_fingerprint`),
  CONSTRAINT `network_provisions_ibfk_1` FOREIGN KEY (`primary_site_id`, `site_id`) REFERENCES `network_sites` (`primary_site_id`, `site_id`),
  CONSTRAINT `CONSTRAINT_1` CHECK (`completed` = 0 or `destination_fingerprint` is not null)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `network_site_origins` (
  `origin` varchar(267) CHARACTER SET ascii COLLATE ascii_bin NOT NULL,
  `primary_site_id` binary(16) NOT NULL,
  `site_id` binary(16) NOT NULL,
  `origin_role` varchar(8) NOT NULL CHECK (`origin_role` = 'public' and octet_length(`origin_role`) = 6 or `origin_role` = 'desk' and octet_length(`origin_role`) = 4),
  PRIMARY KEY (`origin`),
  UNIQUE KEY `primary_site_id` (`primary_site_id`,`site_id`,`origin_role`),
  CONSTRAINT `network_site_origins_ibfk_1` FOREIGN KEY (`primary_site_id`, `site_id`) REFERENCES `network_sites` (`primary_site_id`, `site_id`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `network_sites` (
  `primary_site_id` binary(16) NOT NULL,
  `site_id` binary(16) NOT NULL,
  `host_id` binary(16) NOT NULL,
  `display_name` varchar(120) NOT NULL,
  `version` bigint(20) NOT NULL CHECK (`version` > 0),
  PRIMARY KEY (`primary_site_id`,`site_id`),
  UNIQUE KEY `primary_site_id` (`primary_site_id`,`host_id`),
  CONSTRAINT `network_sites_ibfk_1` FOREIGN KEY (`primary_site_id`) REFERENCES `network_directory` (`primary_site_id`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `news_publication_dates` (
  `site_id` binary(16) NOT NULL,
  `content_id` binary(16) NOT NULL,
  `first_public_at` datetime(6) DEFAULT NULL,
  PRIMARY KEY (`site_id`,`content_id`),
  KEY `news_publication_date_idx` (`site_id`,`first_public_at`,`content_id`),
  KEY `content_id` (`content_id`,`site_id`),
  CONSTRAINT `news_publication_dates_ibfk_1` FOREIGN KEY (`content_id`, `site_id`) REFERENCES `content_items` (`content_id`, `site_id`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `not_found_days` (
  `site_id` binary(16) NOT NULL,
  `host_id` binary(16) NOT NULL,
  `utc_day` int(11) NOT NULL,
  PRIMARY KEY (`site_id`,`utc_day`,`host_id`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `not_found_hits` (
  `site_id` binary(16) NOT NULL,
  `host_id` binary(16) NOT NULL,
  `utc_day` int(11) NOT NULL,
  `normalized_path` varbinary(512) NOT NULL,
  `hits` bigint(20) NOT NULL,
  `last_seen` datetime(6) NOT NULL,
  PRIMARY KEY (`site_id`,`host_id`,`utc_day`,`normalized_path`),
  KEY `site_id` (`site_id`,`utc_day`,`host_id`),
  CONSTRAINT `not_found_hits_ibfk_1` FOREIGN KEY (`site_id`, `utc_day`, `host_id`) REFERENCES `not_found_days` (`site_id`, `utc_day`, `host_id`) ON DELETE CASCADE
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `outbox` (
  `event_id` binary(16) NOT NULL,
  `event_name` varchar(128) NOT NULL,
  `event_version` bigint(20) NOT NULL CHECK (`event_version` > 0),
  `site_id` binary(16) NOT NULL,
  `content_id` binary(16) NOT NULL,
  `revision` bigint(20) NOT NULL CHECK (`revision` > 0),
  `publication_generation` bigint(20) NOT NULL CHECK (`publication_generation` > 0),
  `payload` longtext NOT NULL CHECK (json_valid(`payload`)),
  `created_at` datetime(6) NOT NULL,
  PRIMARY KEY (`event_id`),
  UNIQUE KEY `outbox_site_event` (`site_id`,`event_id`),
  KEY `outbox_publication_lookup` (`content_id`,`site_id`,`publication_generation`),
  CONSTRAINT `outbox_ibfk_1` FOREIGN KEY (`content_id`, `site_id`) REFERENCES `content_items` (`content_id`, `site_id`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `outbox_deliveries` (
  `site_id` binary(16) NOT NULL,
  `event_id` binary(16) NOT NULL,
  `consumer` varbinary(64) NOT NULL,
  `state` varchar(9) NOT NULL CHECK (`state` in ('ready','leased','completed','failed')),
  `attempts` int(11) NOT NULL CHECK (`attempts` >= 0),
  `available_at` datetime(6) NOT NULL,
  `lease_owner` binary(16) DEFAULT NULL,
  `lease_token` binary(16) DEFAULT NULL,
  `failure_reason` varchar(32) NOT NULL,
  PRIMARY KEY (`site_id`,`consumer`,`event_id`),
  KEY `site_id` (`site_id`,`event_id`),
  KEY `outbox_deliveries_ready` (`site_id`,`consumer`,`state`,`available_at`,`event_id`),
  KEY `outbox_deliveries_event_listing` (`event_id`,`site_id`,`consumer`),
  CONSTRAINT `outbox_deliveries_ibfk_1` FOREIGN KEY (`site_id`, `event_id`) REFERENCES `outbox` (`site_id`, `event_id`),
  CONSTRAINT `CONSTRAINT_1` CHECK (`state` = 'leased' and `lease_owner` is not null and `lease_token` is not null or `state` <> 'leased' and `lease_owner` is null and `lease_token` is null)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `pattern_redirect_withdrawals` (
  `site_id` binary(16) NOT NULL,
  `host_id` binary(16) NOT NULL,
  `normalized_path` varbinary(512) NOT NULL,
  PRIMARY KEY (`site_id`,`host_id`,`normalized_path`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `pattern_redirects` (
  `site_id` binary(16) NOT NULL,
  `host_id` binary(16) NOT NULL,
  `locale` varbinary(35) NOT NULL,
  `source_prefix` varbinary(512) NOT NULL,
  `target_prefix` varbinary(512) NOT NULL,
  `status` int(11) NOT NULL CHECK (`status` in (301,302,307,308)),
  `version` bigint(20) NOT NULL CHECK (`version` > 0),
  `active` tinyint(1) NOT NULL CHECK (`active` in (0,1)),
  PRIMARY KEY (`site_id`,`host_id`,`source_prefix`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `postmark_event_sources` (
  `site_id` binary(16) NOT NULL,
  `generation` bigint(20) NOT NULL CHECK (`generation` > 0),
  `enabled` tinyint(1) NOT NULL,
  `server_id` bigint(20) NOT NULL CHECK (`server_id` > 0),
  `stream` varchar(80) CHARACTER SET ascii COLLATE ascii_bin NOT NULL,
  `recipient_key_fingerprint` char(64) CHARACTER SET ascii COLLATE ascii_bin NOT NULL,
  `auth_fingerprint` char(64) CHARACTER SET ascii COLLATE ascii_bin NOT NULL,
  `updated_at` datetime(6) NOT NULL,
  PRIMARY KEY (`site_id`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `postmark_event_traces` (
  `site_id` binary(16) NOT NULL,
  `generation` bigint(20) NOT NULL,
  `trace_digest` char(64) CHARACTER SET ascii COLLATE ascii_bin NOT NULL,
  `event_id` binary(16) NOT NULL,
  PRIMARY KEY (`site_id`,`generation`,`trace_digest`),
  KEY `site_id` (`site_id`,`event_id`),
  CONSTRAINT `postmark_event_traces_ibfk_1` FOREIGN KEY (`site_id`, `event_id`) REFERENCES `postmark_events` (`site_id`, `event_id`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `postmark_events` (
  `site_id` binary(16) NOT NULL,
  `event_id` binary(16) NOT NULL,
  `generation` bigint(20) NOT NULL CHECK (`generation` > 0),
  `semantic_key` char(64) CHARACTER SET ascii COLLATE ascii_bin NOT NULL,
  `kind` varchar(16) CHARACTER SET ascii COLLATE ascii_bin NOT NULL CHECK (`kind` in ('delivery','bounce','complaint')),
  `provider_receipt` varchar(36) CHARACTER SET ascii COLLATE ascii_bin NOT NULL,
  `recipient_digest` char(64) CHARACTER SET ascii COLLATE ascii_bin NOT NULL,
  `bounce_type` int(11) DEFAULT NULL,
  `occurred_at` datetime(6) NOT NULL,
  `received_at` datetime(6) NOT NULL,
  `next_attempt_at` datetime(6) NOT NULL,
  `expires_at` datetime(6) NOT NULL,
  `state` varchar(16) CHARACTER SET ascii COLLATE ascii_bin NOT NULL CHECK (`state` in ('pending','matched','unmatched','ambiguous')),
  `mail_id` binary(16) DEFAULT NULL,
  `attempt` int(11) DEFAULT NULL,
  PRIMARY KEY (`site_id`,`event_id`),
  UNIQUE KEY `site_id` (`site_id`,`generation`,`semantic_key`),
  KEY `postmark_events_pending` (`site_id`,`generation`,`state`,`next_attempt_at`,`event_id`),
  KEY `postmark_events_expiry` (`site_id`,`expires_at`,`event_id`),
  CONSTRAINT `CONSTRAINT_1` CHECK (`mail_id` is null and `attempt` is null or `mail_id` is not null and `attempt` is not null and `attempt` > 0)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `pressprout_restore_state` (
  `singleton` int(11) NOT NULL CHECK (`singleton` = 1),
  `site_id` varchar(36) NOT NULL,
  `cache_epoch` varchar(36) NOT NULL,
  `runtime_digest` char(64) NOT NULL,
  `phase` varchar(10) NOT NULL CHECK (`phase` in ('restoring','verified','ready')),
  PRIMARY KEY (`singleton`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_uca1400_ai_ci;

CREATE TABLE `preview_grants` (
  `site_id` binary(16) NOT NULL,
  `session_digest` binary(32) NOT NULL,
  `token_digest` binary(32) NOT NULL,
  `preview_id` binary(16) NOT NULL,
  `content_id` binary(16) NOT NULL,
  `revision` bigint(20) NOT NULL CHECK (`revision` > 0),
  `locale` varchar(64) NOT NULL,
  `theme_generation` bigint(20) NOT NULL CHECK (`theme_generation` >= 0),
  `theme_id` varchar(128) NOT NULL,
  `theme_version` varchar(128) NOT NULL,
  `theme_digest` varchar(64) NOT NULL,
  `expires_at` datetime(6) NOT NULL,
  `flexible_row_id` binary(16) DEFAULT NULL,
  `site_title` varchar(120) NOT NULL DEFAULT '',
  `tagline` varchar(280) NOT NULL DEFAULT '',
  PRIMARY KEY (`site_id`,`session_digest`,`token_digest`),
  UNIQUE KEY `site_id` (`site_id`,`token_digest`),
  UNIQUE KEY `site_id_2` (`site_id`,`preview_id`),
  KEY `content_id` (`content_id`,`revision`),
  KEY `preview_grants_item_idx` (`site_id`,`content_id`),
  CONSTRAINT `preview_grants_ibfk_1` FOREIGN KEY (`site_id`, `session_digest`) REFERENCES `user_sessions` (`site_id`, `token_digest`) ON DELETE CASCADE,
  CONSTRAINT `preview_grants_ibfk_2` FOREIGN KEY (`content_id`, `revision`) REFERENCES `article_revisions` (`content_id`, `revision`) ON DELETE CASCADE
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `private_blob_releases` (
  `checksum` char(64) NOT NULL,
  `released_at` datetime(6) NOT NULL,
  PRIMARY KEY (`checksum`),
  KEY `private_blob_releases_time_idx` (`released_at`,`checksum`),
  CONSTRAINT `CONSTRAINT_1` CHECK (`checksum` regexp '^[0-9a-f]{64}$')
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `private_file_versions` (
  `site_id` binary(16) NOT NULL,
  `version_id` binary(16) NOT NULL,
  `file_id` binary(16) NOT NULL,
  `checksum` char(64) NOT NULL,
  `byte_length` bigint(20) NOT NULL CHECK (`byte_length` > 0),
  `detected_type` varchar(128) NOT NULL,
  `display_name` varchar(255) NOT NULL,
  `created_at` datetime(6) NOT NULL,
  `editorial` tinyint(1) NOT NULL DEFAULT 0,
  PRIMARY KEY (`site_id`,`version_id`),
  KEY `editorial_media_idx` (`site_id`,`editorial`,`version_id`),
  KEY `media_name_idx` (`site_id`,`display_name`,`version_id`),
  KEY `editorial_media_name_idx` (`site_id`,`editorial`,`display_name`,`version_id`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `public_featured_media` (
  `site_id` binary(16) NOT NULL,
  `version_id` binary(16) NOT NULL,
  `checksum` char(64) NOT NULL,
  `byte_length` bigint(20) NOT NULL CHECK (`byte_length` > 0),
  `width` int(11) NOT NULL CHECK (`width` > 0),
  `height` int(11) NOT NULL CHECK (`height` > 0),
  PRIMARY KEY (`site_id`,`version_id`),
  CONSTRAINT `public_featured_media_ibfk_1` FOREIGN KEY (`site_id`, `version_id`) REFERENCES `private_file_versions` (`site_id`, `version_id`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `public_forms` (
  `site_id` binary(16) NOT NULL,
  `form_key` varbinary(63) NOT NULL,
  `version` bigint(20) NOT NULL CHECK (`version` > 0),
  `type_id` binary(16) NOT NULL,
  `schema_version` bigint(20) NOT NULL,
  `definition` longtext CHARACTER SET utf8mb4 COLLATE utf8mb4_bin NOT NULL CHECK (json_valid(`definition`)),
  `window_minute` bigint(20) NOT NULL,
  `window_count` int(11) NOT NULL CHECK (`window_count` >= 0),
  PRIMARY KEY (`site_id`,`form_key`),
  KEY `type_id` (`type_id`,`site_id`),
  KEY `type_id_2` (`type_id`,`schema_version`),
  CONSTRAINT `public_forms_ibfk_1` FOREIGN KEY (`type_id`, `site_id`) REFERENCES `content_types` (`type_id`, `site_id`),
  CONSTRAINT `public_forms_ibfk_2` FOREIGN KEY (`type_id`, `schema_version`) REFERENCES `schema_versions` (`type_id`, `schema_version`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_uca1400_ai_ci;

CREATE TABLE `public_inline_media` (
  `site_id` binary(16) NOT NULL,
  `version_id` binary(16) NOT NULL,
  `checksum` char(64) NOT NULL,
  `byte_length` bigint(20) NOT NULL CHECK (`byte_length` > 0),
  `width` int(11) NOT NULL CHECK (`width` > 0),
  `height` int(11) NOT NULL CHECK (`height` > 0),
  PRIMARY KEY (`site_id`,`version_id`),
  CONSTRAINT `public_inline_media_ibfk_1` FOREIGN KEY (`site_id`, `version_id`) REFERENCES `private_file_versions` (`site_id`, `version_id`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `publication_event_journal` (
  `site_id` binary(16) NOT NULL,
  `event_id` binary(16) NOT NULL,
  `recorded_at` datetime(6) NOT NULL,
  PRIMARY KEY (`site_id`,`event_id`),
  CONSTRAINT `publication_event_journal_ibfk_1` FOREIGN KEY (`site_id`, `event_id`) REFERENCES `outbox` (`site_id`, `event_id`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `publication_schedules` (
  `schedule_id` binary(16) NOT NULL,
  `site_id` binary(16) NOT NULL,
  `content_id` binary(16) NOT NULL,
  `actor_id` binary(16) NOT NULL,
  `host_id` binary(16) NOT NULL,
  `locale` varchar(64) NOT NULL,
  `revision` bigint(20) NOT NULL CHECK (`revision` > 0),
  `normalized_path` varbinary(512) NOT NULL,
  `visibility` varchar(8) NOT NULL CHECK (`visibility` in ('public','private')),
  `due_at` datetime(6) NOT NULL,
  `display_timezone` varchar(64) NOT NULL,
  `generation` bigint(20) NOT NULL CHECK (`generation` > 0),
  `state` varchar(10) NOT NULL CHECK (`state` in ('pending','completed','canceled','failed')),
  `failure_reason` varchar(32) NOT NULL,
  `publication_generation` bigint(20) NOT NULL CHECK (`publication_generation` >= 0),
  `action` varchar(8) NOT NULL DEFAULT 'publish',
  `expected_public_revision` bigint(20) NOT NULL DEFAULT 0,
  `expected_publication_generation` bigint(20) NOT NULL DEFAULT 0,
  `end_at` datetime(6) DEFAULT NULL,
  `window_started_at` datetime(6) DEFAULT NULL,
  `withdrawal_event_id` binary(16) DEFAULT NULL,
  `campaign_launch` tinyint(1) NOT NULL DEFAULT 0,
  PRIMARY KEY (`schedule_id`),
  UNIQUE KEY `site_id` (`site_id`,`content_id`),
  KEY `content_id` (`content_id`,`site_id`),
  KEY `publication_schedules_due` (`site_id`,`state`,`due_at`,`schedule_id`),
  KEY `publication_schedules_actor_withdrawal` (`site_id`,`actor_id`,`state`,`action`),
  CONSTRAINT `publication_schedules_ibfk_1` FOREIGN KEY (`content_id`, `site_id`) REFERENCES `content_items` (`content_id`, `site_id`),
  CONSTRAINT `publication_schedules_ibfk_2` FOREIGN KEY (`site_id`, `actor_id`) REFERENCES `site_users` (`site_id`, `user_id`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `published_field_values` (
  `content_id` binary(16) NOT NULL,
  `type_id` binary(16) NOT NULL,
  `revision` bigint(20) NOT NULL,
  `publication_generation` bigint(20) NOT NULL,
  `value_id` binary(16) NOT NULL,
  `field_id` binary(16) NOT NULL,
  `parent_value_id` binary(16) DEFAULT NULL,
  `row_id` binary(16) DEFAULT NULL,
  `ordinal` bigint(20) NOT NULL CHECK (`ordinal` >= 0),
  `state` varchar(16) NOT NULL,
  `kind` varchar(32) NOT NULL,
  `layout` varchar(64) DEFAULT NULL,
  `text_value` longtext DEFAULT NULL,
  `integer_value` bigint(20) DEFAULT NULL,
  `decimal_value` decimal(38,12) DEFAULT NULL,
  `boolean_value` tinyint(1) DEFAULT NULL,
  `date_value` date DEFAULT NULL,
  `instant_value` datetime(6) DEFAULT NULL,
  `reference_value` binary(16) DEFAULT NULL,
  `json_value` longtext DEFAULT NULL,
  `currency` varchar(3) DEFAULT NULL,
  `text_hash` binary(32) DEFAULT NULL,
  `numeric_value` decimal(38,12) GENERATED ALWAYS AS (coalesce(`decimal_value`,`integer_value`,`boolean_value`)) STORED,
  PRIMARY KEY (`content_id`,`value_id`),
  KEY `published_field_values_parent_idx` (`content_id`,`parent_value_id`,`field_id`,`ordinal`),
  KEY `published_field_values_tuple_fk` (`content_id`,`type_id`,`revision`,`publication_generation`),
  KEY `published_field_values_numeric_idx` (`field_id`,`currency`,`numeric_value`,`content_id`),
  KEY `published_field_values_date_idx` (`field_id`,`date_value`,`content_id`),
  KEY `published_field_values_instant_idx` (`field_id`,`instant_value`,`content_id`),
  KEY `published_field_values_reference_idx` (`field_id`,`reference_value`,`content_id`),
  KEY `published_field_values_text_hash_idx` (`field_id`,`text_hash`,`content_id`),
  CONSTRAINT `published_field_values_ibfk_2` FOREIGN KEY (`content_id`, `parent_value_id`) REFERENCES `published_field_values` (`content_id`, `value_id`) ON DELETE CASCADE,
  CONSTRAINT `published_field_values_tuple_fk` FOREIGN KEY (`content_id`, `type_id`, `revision`, `publication_generation`) REFERENCES `published_items` (`content_id`, `type_id`, `revision`, `publication_generation`) ON DELETE CASCADE ON UPDATE CASCADE,
  CONSTRAINT `published_field_values_shape_check` CHECK (`state` = 'null' and `row_id` is null and `layout` is null and `currency` is null and `text_value` is null and `integer_value` is null and `decimal_value` is null and `boolean_value` is null and `date_value` is null and `instant_value` is null and `reference_value` is null and `json_value` is null or `state` = 'container' and `row_id` is not null and `layout` is not null and `currency` is null and `text_value` is null and `integer_value` is null and `decimal_value` is null and `boolean_value` is null and `date_value` is null and `instant_value` is null and `reference_value` is null and `json_value` is null or `state` = 'scalar' and `row_id` is null and `layout` is null and case when `text_value` is null then 0 else 1 end + case when `integer_value` is null then 0 else 1 end + case when `decimal_value` is null then 0 else 1 end + case when `boolean_value` is null then 0 else 1 end + case when `date_value` is null then 0 else 1 end + case when `instant_value` is null then 0 else 1 end + case when `reference_value` is null then 0 else 1 end + case when `json_value` is null then 0 else 1 end = 1 and (`kind` = 'text' and `text_value` is not null or `kind` = 'integer' and `integer_value` is not null or (`kind` = 'decimal' or `kind` = 'price') and `decimal_value` is not null or `kind` = 'boolean' and `boolean_value` is not null or `kind` = 'date' and `date_value` is not null or `kind` = 'instant' and `instant_value` is not null or `kind` = 'reference' and `reference_value` is not null or `kind` = 'json' and `json_value` is not null) and (`kind` = 'price' and `currency` is not null or `kind` <> 'price' and `currency` is null)),
  CONSTRAINT `published_field_values_bool_check` CHECK (`boolean_value` is null or `boolean_value` = 0 or `boolean_value` = 1),
  CONSTRAINT `published_field_values_hash_check` CHECK (`kind` = 'text' and `state` = 'scalar' and `text_hash` is not null or (`kind` <> 'text' or `state` <> 'scalar') and `text_hash` is null)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `published_items` (
  `content_id` binary(16) NOT NULL,
  `site_id` binary(16) NOT NULL,
  `type_id` binary(16) NOT NULL,
  `locale` varbinary(35) NOT NULL,
  `revision` bigint(20) NOT NULL CHECK (`revision` > 0),
  `title` varchar(1024) NOT NULL,
  `host_id` binary(16) NOT NULL,
  `canonical_path` varbinary(512) NOT NULL,
  `visibility` varchar(16) NOT NULL CHECK (`visibility` in ('public','private')),
  `published_at` datetime(6) NOT NULL,
  `publication_generation` bigint(20) NOT NULL CHECK (`publication_generation` > 0),
  `noindex` tinyint(1) NOT NULL DEFAULT 0,
  `updated_at` datetime(6) DEFAULT NULL,
  `noimageindex` tinyint(1) DEFAULT NULL,
  `wordpress_feed_member` tinyint(1) NOT NULL DEFAULT 1 CHECK (`wordpress_feed_member` in (0,1)),
  `excerpt` text DEFAULT NULL,
  `sticky` tinyint(1) NOT NULL DEFAULT 0,
  PRIMARY KEY (`content_id`),
  UNIQUE KEY `published_items_generation_key` (`content_id`,`type_id`,`revision`,`publication_generation`),
  KEY `content_id` (`content_id`,`site_id`,`type_id`,`locale`),
  KEY `published_archive_idx` (`site_id`,`locale`,`visibility`,`published_at`,`content_id`),
  KEY `published_type_visibility_content_idx` (`type_id`,`visibility`,`content_id`),
  KEY `sitemap_public_index` (`site_id`,`host_id`,`visibility`,`noindex`,`content_id`),
  KEY `published_host_archive_idx` (`site_id`,`host_id`,`locale`,`visibility`,`published_at`,`content_id`),
  KEY `published_redirect_destinations_idx` (`site_id`,`host_id`,`visibility`,`content_id`),
  KEY `pending_image_index_policy` (`noimageindex`,`content_id`),
  KEY `published_host_type_archive_idx` (`site_id`,`host_id`,`locale`,`visibility`,`type_id`,`published_at`,`content_id`),
  KEY `published_wordpress_feed_idx` (`site_id`,`host_id`,`visibility`,`type_id`,`wordpress_feed_member`,`published_at`,`content_id`),
  KEY `published_sticky_archive_idx` (`site_id`,`host_id`,`locale`,`visibility`,`sticky`,`published_at`,`content_id`),
  KEY `published_sticky_posts_idx` (`site_id`,`host_id`,`locale`,`visibility`,`type_id`,`sticky`,`published_at`,`content_id`),
  CONSTRAINT `published_items_ibfk_1` FOREIGN KEY (`content_id`, `site_id`, `type_id`, `locale`) REFERENCES `content_items` (`content_id`, `site_id`, `type_id`, `locale`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `reading_posts_pages` (
  `site_id` binary(16) NOT NULL,
  `host_id` binary(16) NOT NULL,
  `locale` varchar(35) NOT NULL,
  `content_id` binary(16) NOT NULL,
  PRIMARY KEY (`site_id`,`host_id`,`locale`),
  CONSTRAINT `reading_posts_pages_ibfk_1` FOREIGN KEY (`site_id`, `host_id`) REFERENCES `reading_settings` (`site_id`, `host_id`) ON DELETE CASCADE
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `reading_settings` (
  `site_id` binary(16) NOT NULL,
  `host_id` binary(16) NOT NULL,
  `version` bigint(20) NOT NULL CHECK (`version` > 0),
  `default_locale` varchar(35) NOT NULL,
  `locales` longtext NOT NULL CHECK (json_type(`locales`) = 'ARRAY' and json_length(`locales`) between 1 and 32),
  `posts_per_page` int(11) NOT NULL DEFAULT 20 CHECK (`posts_per_page` between 1 and 100),
  `feed_items` int(11) NOT NULL DEFAULT 20 CHECK (`feed_items` between 1 and 100),
  `feed_content` varchar(7) NOT NULL DEFAULT 'links' CHECK (`feed_content` in ('links','excerpt','full') and octet_length(`feed_content`) = octet_length(trim(`feed_content`))),
  PRIMARY KEY (`site_id`,`host_id`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `reading_site_profiles` (
  `site_id` binary(16) NOT NULL,
  `host_id` binary(16) NOT NULL,
  `locale` varchar(35) NOT NULL,
  `site_title` varchar(120) NOT NULL,
  `tagline` varchar(280) NOT NULL,
  PRIMARY KEY (`site_id`,`host_id`,`locale`),
  CONSTRAINT `reading_site_profiles_ibfk_1` FOREIGN KEY (`site_id`, `host_id`) REFERENCES `reading_settings` (`site_id`, `host_id`) ON DELETE CASCADE,
  CONSTRAINT `CONSTRAINT_1` CHECK (octet_length(`site_title`) > 0 or octet_length(`tagline`) > 0)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `reference_usage_rebuilds` (
  `site_id` binary(16) NOT NULL,
  `after_content_id` binary(16) DEFAULT NULL,
  `after_revision` bigint(20) NOT NULL DEFAULT 0 CHECK (`after_revision` >= 0),
  PRIMARY KEY (`site_id`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `remote_mcp_admission` (
  `site_id` binary(16) NOT NULL,
  `generation` bigint(20) NOT NULL CHECK (`generation` >= 0),
  `enabled` tinyint(1) NOT NULL,
  `config_digest` binary(32) DEFAULT NULL,
  PRIMARY KEY (`site_id`),
  CONSTRAINT `CONSTRAINT_1` CHECK (`enabled` <> 0 and `config_digest` is not null or `enabled` = 0 and `config_digest` is null)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `remote_mcp_grants` (
  `site_id` binary(16) NOT NULL,
  `config_digest` binary(32) NOT NULL,
  `config_generation` bigint(20) NOT NULL CHECK (`config_generation` > 0),
  `grant_id` binary(16) NOT NULL,
  `actor_id` binary(16) NOT NULL,
  `session_digest` binary(32) NOT NULL,
  `client_id` varchar(128) NOT NULL,
  `redirect_uri` varchar(1024) NOT NULL,
  `resource_uri` varchar(1024) NOT NULL,
  `challenge` char(43) NOT NULL,
  `content_id` binary(16) NOT NULL,
  `content_version` bigint(20) NOT NULL CHECK (`content_version` > 0),
  `draft_revision` bigint(20) NOT NULL CHECK (`draft_revision` > 0),
  `share_text` tinyint(1) NOT NULL,
  `share_seo` tinyint(1) NOT NULL,
  `share_media` tinyint(1) NOT NULL,
  `code_digest` binary(32) NOT NULL,
  `code_expires_at` datetime(6) NOT NULL,
  `code_consumed` tinyint(1) NOT NULL,
  `token_digest` binary(32) DEFAULT NULL,
  `approved_at` datetime(6) NOT NULL,
  `expires_at` datetime(6) NOT NULL,
  `revoked` tinyint(1) NOT NULL,
  `grant_format` smallint(6) NOT NULL DEFAULT 1,
  `full_read` tinyint(1) NOT NULL DEFAULT 0,
  `save_draft` tinyint(1) NOT NULL DEFAULT 0,
  `read_history` tinyint(1) NOT NULL DEFAULT 0,
  PRIMARY KEY (`site_id`,`grant_id`),
  UNIQUE KEY `remote_mcp_code_digest` (`site_id`,`code_digest`),
  UNIQUE KEY `remote_mcp_token_digest` (`site_id`,`token_digest`),
  KEY `remote_mcp_grant_expiry` (`site_id`,`expires_at`,`grant_id`),
  KEY `remote_mcp_actor` (`site_id`,`actor_id`,`grant_id`),
  CONSTRAINT `CONSTRAINT_2` CHECK (`code_expires_at` > `approved_at` and `expires_at` >= `code_expires_at`),
  CONSTRAINT `CONSTRAINT_3` CHECK (`code_consumed` <> 0 and `token_digest` is not null or `code_consumed` = 0 and `token_digest` is null),
  CONSTRAINT `remote_mcp_history_scopes` CHECK (`grant_format` = 1 and `full_read` = 0 and `save_draft` = 0 and `read_history` = 0 and (`share_text` <> 0 or `share_seo` <> 0 or `share_media` <> 0) or `grant_format` = 2 and `full_read` <> 0 and `read_history` = 0 or `grant_format` = 3 and `full_read` <> 0 and `read_history` <> 0)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `remote_mcp_pending` (
  `site_id` binary(16) NOT NULL,
  `config_digest` binary(32) NOT NULL,
  `config_generation` bigint(20) NOT NULL CHECK (`config_generation` > 0),
  `pending_id` binary(16) NOT NULL,
  `browser_digest` binary(32) NOT NULL,
  `client_id` varchar(128) NOT NULL,
  `redirect_uri` varchar(1024) NOT NULL,
  `resource_uri` varchar(1024) NOT NULL,
  `challenge` char(43) NOT NULL,
  `requested_scopes` varchar(512) NOT NULL,
  `client_state` varchar(512) DEFAULT NULL,
  `created_at` datetime(6) NOT NULL,
  `expires_at` datetime(6) NOT NULL,
  PRIMARY KEY (`site_id`,`pending_id`),
  KEY `remote_mcp_pending_expiry` (`site_id`,`expires_at`,`pending_id`),
  CONSTRAINT `CONSTRAINT_1` CHECK (`expires_at` > `created_at`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `remote_mcp_pending_operations` (
  `site_id` binary(16) NOT NULL,
  `pending_id` binary(16) NOT NULL,
  `operation_id` varbinary(128) NOT NULL CHECK (octet_length(`operation_id`) between 1 and 128),
  `semantic_version` int(11) NOT NULL CHECK (`semantic_version` between 1 and 2147483647),
  PRIMARY KEY (`site_id`,`pending_id`,`operation_id`),
  CONSTRAINT `remote_mcp_pending_operations_ibfk_1` FOREIGN KEY (`site_id`, `pending_id`) REFERENCES `remote_mcp_pending` (`site_id`, `pending_id`) ON DELETE CASCADE
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `remote_mcp_site_grant_operations` (
  `site_id` binary(16) NOT NULL,
  `grant_id` binary(16) NOT NULL,
  `operation_id` varbinary(128) NOT NULL CHECK (octet_length(`operation_id`) between 1 and 128),
  `semantic_version` int(11) NOT NULL CHECK (`semantic_version` between 1 and 2147483647),
  PRIMARY KEY (`site_id`,`grant_id`,`operation_id`),
  CONSTRAINT `remote_mcp_site_grant_operations_ibfk_1` FOREIGN KEY (`site_id`, `grant_id`) REFERENCES `remote_mcp_site_grants` (`site_id`, `grant_id`) ON DELETE CASCADE
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `remote_mcp_site_grants` (
  `site_id` binary(16) NOT NULL,
  `grant_id` binary(16) NOT NULL,
  `grant_format` smallint(6) NOT NULL DEFAULT 4 CHECK (`grant_format` = 4),
  `config_digest` binary(32) NOT NULL,
  `config_generation` bigint(20) NOT NULL CHECK (`config_generation` > 0),
  `actor_id` binary(16) NOT NULL,
  `session_digest` binary(32) NOT NULL,
  `restore_epoch` binary(16) DEFAULT NULL,
  `client_id` varchar(128) NOT NULL,
  `redirect_uri` varchar(1024) NOT NULL,
  `resource_uri` varchar(1024) NOT NULL,
  `challenge` char(43) NOT NULL,
  `requested_scopes` varchar(512) NOT NULL,
  `code_digest` binary(32) NOT NULL,
  `code_expires_at` datetime(6) NOT NULL,
  `code_consumed` tinyint(1) NOT NULL,
  `token_digest` binary(32) DEFAULT NULL,
  `approved_at` datetime(6) NOT NULL,
  `expires_at` datetime(6) NOT NULL,
  `revoked` tinyint(1) NOT NULL,
  PRIMARY KEY (`site_id`,`grant_id`),
  UNIQUE KEY `remote_mcp_site_grants_code` (`site_id`,`code_digest`),
  UNIQUE KEY `remote_mcp_site_grants_token` (`site_id`,`token_digest`),
  KEY `remote_mcp_site_grants_expiry` (`site_id`,`expires_at`,`grant_id`),
  CONSTRAINT `CONSTRAINT_1` CHECK (`code_expires_at` > `approved_at` and `expires_at` >= `code_expires_at`),
  CONSTRAINT `CONSTRAINT_2` CHECK (`code_consumed` <> 0 and `token_digest` is not null or `code_consumed` = 0 and `token_digest` is null)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `revision_gallery_images` (
  `content_id` binary(16) NOT NULL,
  `revision` bigint(20) NOT NULL,
  `site_id` binary(16) NOT NULL,
  `version_id` binary(16) NOT NULL,
  `field_id` binary(16) NOT NULL,
  PRIMARY KEY (`content_id`,`revision`,`version_id`,`field_id`),
  KEY `revision_gallery_images_version_idx` (`site_id`,`version_id`),
  CONSTRAINT `revision_gallery_images_ibfk_1` FOREIGN KEY (`content_id`, `revision`) REFERENCES `article_revisions` (`content_id`, `revision`) ON DELETE CASCADE,
  CONSTRAINT `revision_gallery_images_ibfk_2` FOREIGN KEY (`site_id`, `version_id`) REFERENCES `private_file_versions` (`site_id`, `version_id`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `revision_inline_images` (
  `content_id` binary(16) NOT NULL,
  `revision` bigint(20) NOT NULL,
  `site_id` binary(16) NOT NULL,
  `version_id` binary(16) NOT NULL,
  `direct_reference` tinyint(1) NOT NULL DEFAULT 1,
  PRIMARY KEY (`content_id`,`revision`,`version_id`),
  KEY `revision_inline_images_version_idx` (`site_id`,`version_id`),
  CONSTRAINT `revision_inline_images_ibfk_1` FOREIGN KEY (`content_id`, `revision`) REFERENCES `article_revisions` (`content_id`, `revision`) ON DELETE CASCADE,
  CONSTRAINT `revision_inline_images_ibfk_2` FOREIGN KEY (`site_id`, `version_id`) REFERENCES `private_file_versions` (`site_id`, `version_id`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `revision_reference_uses` (
  `site_id` binary(16) NOT NULL,
  `target_kind` varchar(8) NOT NULL CHECK (`target_kind` in ('article','media')),
  `target_id` binary(16) NOT NULL,
  `content_id` binary(16) NOT NULL,
  `revision` bigint(20) NOT NULL,
  `ordinal` int(11) NOT NULL CHECK (`ordinal` >= 0),
  `occurrence_path` varchar(1450) NOT NULL,
  `field_key` varchar(128) NOT NULL,
  `target_revision` bigint(20) NOT NULL DEFAULT 0 CHECK (`target_revision` >= 0),
  PRIMARY KEY (`site_id`,`target_kind`,`target_id`,`content_id`,`revision`,`ordinal`),
  UNIQUE KEY `site_id` (`site_id`,`content_id`,`revision`,`ordinal`),
  CONSTRAINT `revision_reference_uses_ibfk_1` FOREIGN KEY (`site_id`, `content_id`, `revision`) REFERENCES `revision_usage_sets` (`site_id`, `content_id`, `revision`) ON DELETE CASCADE
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `revision_shared_editions` (
  `content_id` binary(16) NOT NULL,
  `revision` bigint(20) NOT NULL CHECK (`revision` > 0),
  `edition_id` binary(16) NOT NULL,
  PRIMARY KEY (`content_id`,`revision`),
  KEY `edition_id` (`edition_id`),
  CONSTRAINT `revision_shared_editions_ibfk_1` FOREIGN KEY (`content_id`, `revision`) REFERENCES `article_revisions` (`content_id`, `revision`),
  CONSTRAINT `revision_shared_editions_ibfk_2` FOREIGN KEY (`edition_id`) REFERENCES `shared_field_editions` (`edition_id`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `revision_usage_sets` (
  `site_id` binary(16) NOT NULL,
  `content_id` binary(16) NOT NULL,
  `revision` bigint(20) NOT NULL,
  `occurrence_count` int(11) NOT NULL CHECK (`occurrence_count` > 0),
  PRIMARY KEY (`site_id`,`content_id`,`revision`),
  KEY `content_id` (`content_id`,`site_id`),
  KEY `content_id_2` (`content_id`,`revision`),
  CONSTRAINT `revision_usage_sets_ibfk_1` FOREIGN KEY (`content_id`, `site_id`) REFERENCES `content_items` (`content_id`, `site_id`) ON DELETE CASCADE,
  CONSTRAINT `revision_usage_sets_ibfk_2` FOREIGN KEY (`content_id`, `revision`) REFERENCES `article_revisions` (`content_id`, `revision`) ON DELETE CASCADE
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `routes` (
  `site_id` binary(16) NOT NULL,
  `host_id` binary(16) NOT NULL,
  `normalized_path` varbinary(512) NOT NULL,
  `content_id` binary(16) NOT NULL,
  `kind` varchar(16) NOT NULL CHECK (`kind` in ('canonical','redirect')),
  `redirect_status` smallint(6) NOT NULL DEFAULT 308,
  PRIMARY KEY (`site_id`,`host_id`,`normalized_path`),
  KEY `routes_owner_idx` (`content_id`,`site_id`),
  KEY `routes_redirect_listing_idx` (`content_id`,`site_id`,`host_id`,`kind`,`normalized_path`),
  CONSTRAINT `routes_ibfk_1` FOREIGN KEY (`content_id`, `site_id`) REFERENCES `content_items` (`content_id`, `site_id`),
  CONSTRAINT `routes_redirect_status_valid` CHECK (`redirect_status` in (301,302,307,308) and (`kind` = 'redirect' or `redirect_status` = 308))
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `schema_gallery_fields` (
  `type_id` binary(16) NOT NULL,
  `schema_version` bigint(20) NOT NULL,
  `field_id` binary(16) NOT NULL,
  PRIMARY KEY (`type_id`,`schema_version`,`field_id`),
  CONSTRAINT `schema_gallery_fields_ibfk_1` FOREIGN KEY (`type_id`, `schema_version`) REFERENCES `schema_versions` (`type_id`, `schema_version`) ON DELETE CASCADE
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `schema_versions` (
  `type_id` binary(16) NOT NULL,
  `schema_version` bigint(20) NOT NULL CHECK (`schema_version` > 0),
  `definition` longtext NOT NULL CHECK (json_valid(`definition`)),
  `field_groups` longtext DEFAULT NULL CHECK (json_valid(`field_groups`)),
  PRIMARY KEY (`type_id`,`schema_version`),
  CONSTRAINT `schema_versions_ibfk_1` FOREIGN KEY (`type_id`) REFERENCES `content_types` (`type_id`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `search_settings` (
  `site_id` binary(16) NOT NULL,
  `host_id` binary(16) NOT NULL,
  `version` bigint(20) NOT NULL CHECK (`version` > 0),
  `mode` varchar(16) NOT NULL CHECK (`mode` in ('runtime','keyword','hybrid')),
  `profile_id` varchar(64) NOT NULL,
  PRIMARY KEY (`site_id`,`host_id`),
  CONSTRAINT `CONSTRAINT_1` CHECK (`mode` = 'hybrid' and octet_length(`profile_id`) = 64 or `mode` in ('runtime','keyword') and octet_length(`profile_id`) = 0)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `section_public_approvals` (
  `site_id` binary(16) NOT NULL,
  `content_id` binary(16) NOT NULL,
  `revision` bigint(20) NOT NULL,
  `publisher_id` binary(16) NOT NULL,
  `approved_at` datetime(6) NOT NULL,
  PRIMARY KEY (`site_id`,`content_id`,`revision`),
  KEY `content_id` (`content_id`,`site_id`),
  KEY `content_id_2` (`content_id`,`revision`),
  CONSTRAINT `section_public_approvals_ibfk_1` FOREIGN KEY (`content_id`, `site_id`) REFERENCES `content_items` (`content_id`, `site_id`),
  CONSTRAINT `section_public_approvals_ibfk_2` FOREIGN KEY (`content_id`, `revision`) REFERENCES `article_revisions` (`content_id`, `revision`),
  CONSTRAINT `CONSTRAINT_1` CHECK (`revision` > 0)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `security_events` (
  `site_id` binary(16) NOT NULL,
  `event_id` binary(16) NOT NULL,
  `kind` varchar(16) NOT NULL CHECK (`kind` in ('ip_blocked','rate_limited','locked_out')),
  `address` varchar(45) NOT NULL CHECK (`address` <> ''),
  `scope` varchar(64) NOT NULL,
  `attempts` int(11) NOT NULL CHECK (`attempts` > 0),
  `first_at` datetime(6) NOT NULL,
  `last_at` datetime(6) NOT NULL,
  PRIMARY KEY (`site_id`,`event_id`),
  KEY `security_events_recent` (`site_id`,`last_at`),
  KEY `security_events_address` (`site_id`,`address`,`last_at`),
  CONSTRAINT `CONSTRAINT_1` CHECK (`last_at` >= `first_at`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `security_ip_rules` (
  `site_id` binary(16) NOT NULL,
  `rule_id` binary(16) NOT NULL,
  `network` varchar(43) NOT NULL CHECK (`network` <> ''),
  `action` varchar(5) NOT NULL CHECK (`action` in ('allow','block')),
  `note` varchar(200) NOT NULL,
  `created_at` datetime(6) NOT NULL,
  `created_by` binary(16) DEFAULT NULL,
  `expires_at` datetime(6) DEFAULT NULL,
  PRIMARY KEY (`site_id`,`rule_id`),
  UNIQUE KEY `security_ip_rules_network` (`site_id`,`network`),
  KEY `security_ip_rules_expiry` (`site_id`,`expires_at`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `shared_field_editions` (
  `edition_id` binary(16) NOT NULL,
  `site_id` binary(16) NOT NULL,
  `translation_group_id` binary(16) NOT NULL,
  `type_id` binary(16) NOT NULL,
  `schema_version` bigint(20) NOT NULL CHECK (`schema_version` > 0),
  `fields` longtext NOT NULL CHECK (json_valid(`fields`)),
  `created_at` datetime(6) NOT NULL,
  PRIMARY KEY (`edition_id`),
  KEY `type_id` (`type_id`,`schema_version`),
  KEY `shared_edition_group` (`translation_group_id`,`site_id`,`type_id`,`created_at`,`edition_id`),
  CONSTRAINT `shared_field_editions_ibfk_1` FOREIGN KEY (`translation_group_id`, `site_id`, `type_id`) REFERENCES `translation_groups` (`translation_group_id`, `site_id`, `type_id`),
  CONSTRAINT `shared_field_editions_ibfk_2` FOREIGN KEY (`type_id`, `schema_version`) REFERENCES `schema_versions` (`type_id`, `schema_version`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `sign_in_limits` (
  `site_id` binary(16) NOT NULL,
  `bucket` binary(32) NOT NULL,
  `attempts` int(11) NOT NULL CHECK (`attempts` >= 0),
  `expires_at` datetime(6) NOT NULL,
  `scope` varchar(32) DEFAULT NULL CHECK (`scope` <> ''),
  `attempt_limit` int(11) DEFAULT NULL CHECK (`attempt_limit` > 0),
  PRIMARY KEY (`site_id`,`bucket`),
  KEY `sign_in_limits_expiry` (`expires_at`),
  KEY `sign_in_limits_site_expiry` (`site_id`,`expires_at`,`bucket`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `site_account_audit` (
  `site_id` binary(16) NOT NULL,
  `audit_id` binary(16) NOT NULL,
  `actor_id` binary(16) DEFAULT NULL,
  `action` varchar(64) NOT NULL CHECK (`action` <> ''),
  `user_id` binary(16) DEFAULT NULL,
  `role_id` varbinary(48) DEFAULT NULL,
  `details` longtext NOT NULL CHECK (json_type(`details`) = 'OBJECT' and octet_length(`details`) <= 4096),
  `created_at` datetime(6) NOT NULL,
  PRIMARY KEY (`site_id`,`audit_id`),
  KEY `site_account_audit_user` (`site_id`,`user_id`,`audit_id`),
  KEY `site_account_audit_role` (`site_id`,`role_id`,`audit_id`),
  KEY `site_id` (`site_id`,`actor_id`),
  CONSTRAINT `site_account_audit_ibfk_1` FOREIGN KEY (`site_id`, `actor_id`) REFERENCES `site_users` (`site_id`, `user_id`),
  CONSTRAINT `site_account_audit_ibfk_2` FOREIGN KEY (`site_id`, `user_id`) REFERENCES `site_users` (`site_id`, `user_id`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `site_api_key_admission` (
  `site_id` binary(16) NOT NULL,
  `kind` varbinary(16) NOT NULL CHECK (`kind` in ('issuance','lifecycle','request')),
  `event_count` bigint(20) NOT NULL CHECK (`event_count` >= 0 and `event_count` <= 8000),
  `dropped_count` bigint(20) NOT NULL CHECK (`dropped_count` >= 0 and `dropped_count` <= 9007199254740991),
  `updated_at` datetime(6) NOT NULL,
  PRIMARY KEY (`site_id`,`kind`),
  CONSTRAINT `CONSTRAINT_1` CHECK (`kind` = 'issuance' and `event_count` = 0 and `dropped_count` = 0 or `kind` = 'lifecycle' and `event_count` <= 2000 or `kind` = 'request')
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `site_api_key_events` (
  `site_id` binary(16) NOT NULL,
  `event_id` binary(16) NOT NULL,
  `pool` varbinary(16) NOT NULL CHECK (`pool` in ('lifecycle','request')),
  `key_id` binary(16) DEFAULT NULL,
  `actor_id` binary(16) DEFAULT NULL,
  `owner_id` binary(16) DEFAULT NULL,
  `operation_id` varbinary(128) NOT NULL,
  `action` varbinary(32) NOT NULL,
  `outcome` varbinary(24) NOT NULL CHECK (`outcome` in ('committed','prepared','authorized','refused','unknown')),
  `reason` varbinary(32) NOT NULL CHECK (`reason` in ('','expired','owner_changed','restore','owner_erased','owner_revoked','operator_revoked','scope','credentials','conflict','unavailable','unsupported','origin','transport','ambiguous','invalid')),
  `key_version` bigint(20) NOT NULL CHECK (`key_version` >= 0 and `key_version` <= 9007199254740991),
  `target_id` binary(16) DEFAULT NULL,
  `correlation_id` binary(16) NOT NULL,
  `created_at` datetime(6) NOT NULL,
  PRIMARY KEY (`site_id`,`event_id`),
  KEY `site_api_key_events_pool` (`site_id`,`pool`,`created_at`,`event_id`),
  KEY `site_api_key_events_key` (`site_id`,`key_id`,`created_at`,`event_id`),
  CONSTRAINT `CONSTRAINT_1` CHECK (`pool` <> 'lifecycle' or `key_id` is not null and `owner_id` is not null),
  CONSTRAINT `site_api_key_exact_event_operations` CHECK (octet_length(`operation_id`) <= 128),
  CONSTRAINT `site_api_key_event_actions` CHECK (`action` in ('created','rotated','reduced','revoked','retired','restore_disarmed','owner_erased','read_prepared','save_committed','release_authorized','refused','operation_prepared','operation_committed'))
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `site_api_keys` (
  `site_id` binary(16) NOT NULL,
  `key_id` binary(16) NOT NULL,
  `owner_id` binary(16) NOT NULL,
  `created_by` binary(16) NOT NULL,
  `name` varchar(80) NOT NULL CHECK (octet_length(`name`) <= 320),
  `secret_digest` varbinary(32) DEFAULT NULL CHECK (`secret_digest` is null or octet_length(`secret_digest`) = 32),
  `key_version` bigint(20) NOT NULL CHECK (`key_version` > 0 and `key_version` <= 9007199254740991),
  `credential_version` bigint(20) NOT NULL CHECK (`credential_version` > 0),
  `policy_version` int(11) NOT NULL CHECK (`policy_version` = 1),
  `restore_epoch` binary(16) DEFAULT NULL,
  `scope_locale` varchar(64) DEFAULT NULL,
  `created_at` datetime(6) NOT NULL,
  `updated_at` datetime(6) NOT NULL,
  `expires_at` datetime(6) NOT NULL,
  `revoked_at` datetime(6) DEFAULT NULL,
  `revoked_reason` varbinary(32) NOT NULL,
  `last_used_at` datetime(6) DEFAULT NULL,
  `capabilities` bigint(20) NOT NULL DEFAULT 0,
  PRIMARY KEY (`site_id`,`key_id`),
  KEY `site_api_keys_owner` (`site_id`,`owner_id`,`key_id`),
  CONSTRAINT `site_api_keys_ibfk_1` FOREIGN KEY (`site_id`, `owner_id`) REFERENCES `site_users` (`site_id`, `user_id`),
  CONSTRAINT `CONSTRAINT_1` CHECK (`created_by` = `owner_id`),
  CONSTRAINT `CONSTRAINT_2` CHECK (`updated_at` >= `created_at` and `expires_at` > `created_at`),
  CONSTRAINT `CONSTRAINT_3` CHECK (`secret_digest` is null = (`revoked_at` is not null)),
  CONSTRAINT `CONSTRAINT_4` CHECK (`revoked_at` is null and `revoked_reason` = '' or `revoked_at` >= `created_at` and `revoked_reason` in ('owner_revoked','operator_revoked','expired','owner_changed','restore','owner_erased')),
  CONSTRAINT `CONSTRAINT_5` CHECK (`last_used_at` is null or `last_used_at` >= `created_at` and `last_used_at` <= `expires_at`),
  CONSTRAINT `CONSTRAINT_6` CHECK (`scope_locale` is null or `scope_locale` <> ''),
  CONSTRAINT `site_api_keys_capabilities` CHECK (`capabilities` between 0 and 8191 and (`revoked_at` is not null or `capabilities` > 0))
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `site_general_settings` (
  `site_id` binary(16) NOT NULL,
  `version` bigint(20) NOT NULL CHECK (`version` > 0),
  `time_zone` varchar(64) NOT NULL,
  `date_format` varchar(64) NOT NULL,
  `time_format` varchar(64) NOT NULL,
  `week_start` smallint(6) NOT NULL CHECK (`week_start` between 0 and 6),
  `admin_email` varchar(254) NOT NULL,
  PRIMARY KEY (`site_id`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `site_installation` (
  `singleton` int(11) NOT NULL CHECK (`singleton` = 1),
  `site_id` binary(16) NOT NULL,
  `host_id` binary(16) NOT NULL,
  `post_type_id` binary(16) NOT NULL,
  `page_type_id` binary(16) NOT NULL,
  PRIMARY KEY (`singleton`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `site_mail_settings` (
  `site_id` binary(16) NOT NULL,
  `version` bigint(20) NOT NULL CHECK (`version` > 0),
  `notification_sender` varchar(254) NOT NULL,
  `desk_origin` varchar(255) NOT NULL,
  `locale` varchar(35) NOT NULL CHECK (`locale` <> ''),
  `updated_at` datetime(6) NOT NULL,
  `updated_by` binary(16) DEFAULT NULL,
  PRIMARY KEY (`site_id`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `site_option_editions` (
  `site_id` binary(16) NOT NULL,
  `page_key` varchar(64) NOT NULL,
  `locale` varchar(35) NOT NULL,
  `version` bigint(20) NOT NULL CHECK (`version` > 0),
  `fields` longtext NOT NULL CHECK (json_valid(`fields`)),
  PRIMARY KEY (`site_id`,`page_key`,`locale`),
  CONSTRAINT `site_option_editions_ibfk_1` FOREIGN KEY (`site_id`, `page_key`) REFERENCES `site_option_pages` (`site_id`, `page_key`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `site_option_pages` (
  `site_id` binary(16) NOT NULL,
  `page_key` varchar(64) NOT NULL,
  `title` varchar(160) NOT NULL,
  `version` bigint(20) NOT NULL CHECK (`version` > 0),
  `definition` longtext NOT NULL CHECK (json_valid(`definition`)),
  PRIMARY KEY (`site_id`,`page_key`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `site_roles` (
  `site_id` binary(16) NOT NULL,
  `role_id` varbinary(48) NOT NULL,
  `label` varchar(128) NOT NULL,
  `capabilities` smallint(6) NOT NULL CHECK (`capabilities` between 0 and 8191),
  `version` bigint(20) NOT NULL CHECK (`version` > 0),
  PRIMARY KEY (`site_id`,`role_id`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `site_seo_noindex_types` (
  `site_id` binary(16) NOT NULL,
  `type_key` varbinary(64) NOT NULL,
  PRIMARY KEY (`site_id`,`type_key`),
  CONSTRAINT `site_seo_noindex_types_settings` FOREIGN KEY (`site_id`) REFERENCES `site_seo_settings` (`site_id`) ON DELETE CASCADE
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `site_seo_settings` (
  `site_id` binary(16) NOT NULL,
  `version` bigint(20) NOT NULL CHECK (`version` > 0),
  `definition` longtext NOT NULL CHECK (json_valid(`definition`)),
  PRIMARY KEY (`site_id`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `site_user_devices` (
  `site_id` binary(16) NOT NULL,
  `user_id` binary(16) NOT NULL,
  `device_digest` binary(32) NOT NULL,
  `first_seen_at` datetime(6) NOT NULL,
  `last_seen_at` datetime(6) NOT NULL,
  PRIMARY KEY (`site_id`,`user_id`,`device_digest`),
  KEY `site_user_devices_seen` (`site_id`,`last_seen_at`),
  CONSTRAINT `site_user_devices_account` FOREIGN KEY (`site_id`, `user_id`) REFERENCES `site_users` (`site_id`, `user_id`) ON DELETE CASCADE
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `site_user_grant_changes` (
  `site_id` binary(16) NOT NULL,
  `user_id` binary(16) NOT NULL,
  `version` bigint(20) NOT NULL,
  `actor_id` binary(16) NOT NULL,
  `changed_at` datetime(6) NOT NULL,
  `before_role` varchar(48) NOT NULL,
  `before_locale` varbinary(64) NOT NULL,
  `after_role` varchar(48) NOT NULL,
  `after_locale` varbinary(64) NOT NULL,
  PRIMARY KEY (`site_id`,`user_id`,`version`),
  KEY `site_id` (`site_id`,`actor_id`),
  CONSTRAINT `site_user_grant_changes_ibfk_1` FOREIGN KEY (`site_id`, `user_id`) REFERENCES `site_users` (`site_id`, `user_id`),
  CONSTRAINT `site_user_grant_changes_ibfk_2` FOREIGN KEY (`site_id`, `actor_id`) REFERENCES `site_users` (`site_id`, `user_id`),
  CONSTRAINT `site_user_grant_changes_version` CHECK (`version` = 1 and `before_role` = '' and `before_locale` = '' or `version` > 1 and `before_role` <> '')
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `site_user_preferences` (
  `site_id` binary(16) NOT NULL,
  `user_id` binary(16) NOT NULL,
  `preference_key` varchar(32) NOT NULL,
  `version` bigint(20) NOT NULL CHECK (`version` > 0),
  `preferences` longtext NOT NULL CHECK (json_valid(`preferences`)),
  PRIMARY KEY (`site_id`,`user_id`,`preference_key`),
  CONSTRAINT `site_user_preferences_ibfk_1` FOREIGN KEY (`site_id`, `user_id`) REFERENCES `site_users` (`site_id`, `user_id`) ON DELETE CASCADE
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `site_user_recovery` (
  `site_id` binary(16) NOT NULL,
  `user_id` binary(16) NOT NULL,
  `email` varchar(254) NOT NULL CHECK (octet_length(`email`) between 1 and 254),
  `token_digest` binary(32) DEFAULT NULL,
  `expires_at` datetime(6) DEFAULT NULL,
  `credential_version` bigint(20) DEFAULT NULL CHECK (`credential_version` > 0),
  `mail_id` binary(16) DEFAULT NULL,
  PRIMARY KEY (`site_id`,`user_id`),
  UNIQUE KEY `site_user_recovery_token` (`site_id`,`token_digest`),
  UNIQUE KEY `site_user_recovery_mail` (`site_id`,`mail_id`),
  CONSTRAINT `site_user_recovery_ibfk_1` FOREIGN KEY (`site_id`, `user_id`) REFERENCES `site_users` (`site_id`, `user_id`) ON DELETE CASCADE,
  CONSTRAINT `CONSTRAINT_1` CHECK (`token_digest` is null and `expires_at` is null and `credential_version` is null and `mail_id` is null or `token_digest` is not null and `expires_at` is not null and `credential_version` is not null and `mail_id` is not null)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `site_user_recovery_codes` (
  `site_id` binary(16) NOT NULL,
  `user_id` binary(16) NOT NULL,
  `code_digest` binary(32) NOT NULL,
  PRIMARY KEY (`site_id`,`user_id`,`code_digest`),
  CONSTRAINT `site_user_recovery_codes_ibfk_1` FOREIGN KEY (`site_id`, `user_id`) REFERENCES `site_user_totp` (`site_id`, `user_id`) ON DELETE CASCADE
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_uca1400_ai_ci;

CREATE TABLE `site_user_recovery_confirmations` (
  `site_id` binary(16) NOT NULL,
  `user_id` binary(16) NOT NULL,
  `email` varchar(254) NOT NULL CHECK (octet_length(`email`) between 1 and 254),
  `token_digest` binary(32) NOT NULL,
  `credential_version` bigint(20) NOT NULL CHECK (`credential_version` > 0),
  `expires_at` datetime(6) NOT NULL,
  `mail_id` binary(16) NOT NULL,
  PRIMARY KEY (`site_id`,`user_id`),
  UNIQUE KEY `site_user_recovery_confirmation_token` (`site_id`,`token_digest`),
  UNIQUE KEY `site_user_recovery_confirmation_mail` (`site_id`,`mail_id`),
  CONSTRAINT `site_user_recovery_confirmations_ibfk_1` FOREIGN KEY (`site_id`, `user_id`) REFERENCES `site_users` (`site_id`, `user_id`) ON DELETE CASCADE
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `site_user_totp` (
  `site_id` binary(16) NOT NULL,
  `user_id` binary(16) NOT NULL,
  `sealed_seed` varbinary(512) NOT NULL CHECK (octet_length(`sealed_seed`) > 0),
  `last_counter` bigint(20) NOT NULL CHECK (`last_counter` >= 0),
  PRIMARY KEY (`site_id`,`user_id`),
  CONSTRAINT `site_user_totp_ibfk_1` FOREIGN KEY (`site_id`, `user_id`) REFERENCES `site_users` (`site_id`, `user_id`) ON DELETE CASCADE
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_uca1400_ai_ci;

CREATE TABLE `site_users` (
  `site_id` binary(16) NOT NULL,
  `user_id` binary(16) NOT NULL,
  `username` varbinary(64) DEFAULT NULL,
  `password_verifier` varchar(128) NOT NULL,
  `credential_version` bigint(20) NOT NULL DEFAULT 1 CHECK (`credential_version` > 0),
  `role` varchar(16) DEFAULT NULL CHECK (`role` in ('admin','editor','translator','publisher')),
  `locale` varbinary(64) NOT NULL,
  `custom_role` varbinary(48) DEFAULT NULL,
  `erased_at` datetime(6) DEFAULT NULL,
  PRIMARY KEY (`site_id`,`user_id`),
  UNIQUE KEY `site_id` (`site_id`,`username`),
  KEY `site_users_custom_role_idx` (`site_id`,`custom_role`),
  CONSTRAINT `site_users_custom_role_fk` FOREIGN KEY (`site_id`, `custom_role`) REFERENCES `site_roles` (`site_id`, `role_id`),
  CONSTRAINT `site_users_erasure_state` CHECK (`erased_at` is null and `username` is not null and `username` <> '' and `password_verifier` <> '' and `role` is null <> (`custom_role` is null) or `erased_at` is not null and `username` is null and `password_verifier` = '' and `role` is null and `custom_role` is null and `locale` = '')
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `storage_upgrades` (
  `upgrade_key` varchar(64) NOT NULL,
  `completed_at` datetime(6) DEFAULT NULL,
  PRIMARY KEY (`upgrade_key`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `taxonomy_field_editions` (
  `site_id` binary(16) NOT NULL,
  `kind` varbinary(16) NOT NULL CHECK (`kind` in ('category','tag')),
  `group_key` varbinary(64) NOT NULL,
  `term_id` binary(16) NOT NULL,
  `locale` varbinary(35) NOT NULL,
  `version` bigint(20) NOT NULL CHECK (`version` > 0),
  `fields` longtext NOT NULL CHECK (json_valid(`fields`)),
  PRIMARY KEY (`site_id`,`kind`,`group_key`,`term_id`,`locale`),
  KEY `site_id` (`site_id`,`locale`,`term_id`),
  KEY `site_id_2` (`site_id`,`term_id`,`kind`),
  CONSTRAINT `taxonomy_field_editions_ibfk_1` FOREIGN KEY (`site_id`, `kind`, `group_key`) REFERENCES `taxonomy_field_groups` (`site_id`, `kind`, `group_key`),
  CONSTRAINT `taxonomy_field_editions_ibfk_2` FOREIGN KEY (`site_id`, `locale`, `term_id`) REFERENCES `taxonomy_localizations` (`site_id`, `locale`, `term_id`),
  CONSTRAINT `taxonomy_field_editions_ibfk_3` FOREIGN KEY (`site_id`, `term_id`, `kind`) REFERENCES `taxonomy_terms` (`site_id`, `term_id`, `kind`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `taxonomy_field_groups` (
  `site_id` binary(16) NOT NULL,
  `kind` varbinary(16) NOT NULL CHECK (`kind` in ('category','tag')),
  `group_key` varbinary(64) NOT NULL,
  `title` varchar(160) NOT NULL,
  `version` bigint(20) NOT NULL CHECK (`version` > 0),
  `definition` longtext NOT NULL CHECK (json_valid(`definition`)),
  PRIMARY KEY (`site_id`,`kind`,`group_key`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `taxonomy_localizations` (
  `site_id` binary(16) NOT NULL,
  `term_id` binary(16) NOT NULL,
  `kind` varbinary(16) NOT NULL,
  `locale` varbinary(35) NOT NULL,
  `label` varchar(255) NOT NULL,
  `normalized_slug` varbinary(512) NOT NULL,
  `description` varchar(4000) NOT NULL DEFAULT '',
  PRIMARY KEY (`site_id`,`locale`,`term_id`),
  UNIQUE KEY `site_id` (`site_id`,`locale`,`kind`,`normalized_slug`),
  KEY `site_id_2` (`site_id`,`term_id`,`kind`),
  KEY `taxonomy_localizations_term_locale_idx` (`site_id`,`term_id`,`locale`),
  CONSTRAINT `taxonomy_localizations_ibfk_1` FOREIGN KEY (`site_id`, `term_id`, `kind`) REFERENCES `taxonomy_terms` (`site_id`, `term_id`, `kind`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `taxonomy_slug_claims` (
  `site_id` binary(16) NOT NULL,
  `locale` varbinary(35) NOT NULL,
  `kind` varbinary(16) NOT NULL,
  `normalized_slug` varbinary(512) NOT NULL,
  `term_id` binary(16) NOT NULL,
  PRIMARY KEY (`site_id`,`locale`,`kind`,`normalized_slug`),
  KEY `taxonomy_slug_claims_owner_idx` (`site_id`,`locale`,`term_id`,`normalized_slug`),
  KEY `site_id` (`site_id`,`term_id`,`kind`),
  CONSTRAINT `taxonomy_slug_claims_ibfk_1` FOREIGN KEY (`site_id`, `term_id`, `kind`) REFERENCES `taxonomy_terms` (`site_id`, `term_id`, `kind`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `taxonomy_terms` (
  `site_id` binary(16) NOT NULL,
  `term_id` binary(16) NOT NULL,
  `kind` varbinary(16) NOT NULL CHECK (`kind` in ('category','tag')),
  `parent_id` binary(16) DEFAULT NULL,
  PRIMARY KEY (`site_id`,`term_id`),
  UNIQUE KEY `site_id` (`site_id`,`term_id`,`kind`),
  KEY `taxonomy_term_parent_idx` (`site_id`,`parent_id`,`kind`),
  CONSTRAINT `taxonomy_term_parent_fk` FOREIGN KEY (`site_id`, `parent_id`, `kind`) REFERENCES `taxonomy_terms` (`site_id`, `term_id`, `kind`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `term_assignments` (
  `site_id` binary(16) NOT NULL,
  `content_id` binary(16) NOT NULL,
  `revision` bigint(20) NOT NULL CHECK (`revision` > 0),
  `term_id` binary(16) NOT NULL,
  PRIMARY KEY (`content_id`,`revision`,`term_id`),
  KEY `content_id` (`content_id`,`site_id`),
  KEY `term_assignments_term` (`site_id`,`term_id`,`content_id`,`revision`),
  CONSTRAINT `term_assignments_ibfk_1` FOREIGN KEY (`content_id`, `revision`) REFERENCES `article_revisions` (`content_id`, `revision`),
  CONSTRAINT `term_assignments_ibfk_2` FOREIGN KEY (`content_id`, `site_id`) REFERENCES `content_items` (`content_id`, `site_id`),
  CONSTRAINT `term_assignments_ibfk_3` FOREIGN KEY (`site_id`, `term_id`) REFERENCES `taxonomy_terms` (`site_id`, `term_id`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `theme_activations` (
  `site_id` binary(16) NOT NULL,
  `generation` bigint(20) NOT NULL CHECK (`generation` > 0),
  `theme_id` varchar(128) NOT NULL,
  `theme_version` varchar(128) NOT NULL,
  `release_digest` varchar(64) NOT NULL,
  `actor_id` binary(16) DEFAULT NULL,
  `activated_at` datetime(6) DEFAULT NULL,
  PRIMARY KEY (`site_id`,`generation`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `translation_groups` (
  `translation_group_id` binary(16) NOT NULL,
  `site_id` binary(16) NOT NULL,
  `type_id` binary(16) NOT NULL,
  `source_content_id` binary(16) DEFAULT NULL,
  PRIMARY KEY (`translation_group_id`),
  UNIQUE KEY `translation_group_id` (`translation_group_id`,`site_id`,`type_id`),
  KEY `type_id` (`type_id`,`site_id`),
  CONSTRAINT `translation_groups_ibfk_1` FOREIGN KEY (`type_id`, `site_id`) REFERENCES `content_types` (`type_id`, `site_id`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `type_provision_steps` (
  `type_id` binary(16) NOT NULL,
  `step_name` varbinary(64) NOT NULL,
  `checksum` varbinary(64) NOT NULL,
  `completed_at` datetime(6) DEFAULT NULL,
  PRIMARY KEY (`type_id`,`step_name`),
  CONSTRAINT `type_provision_steps_ibfk_1` FOREIGN KEY (`type_id`) REFERENCES `content_types` (`type_id`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `type_schema_updates` (
  `type_id` binary(16) NOT NULL,
  `base_version` bigint(20) NOT NULL,
  `target_version` bigint(20) NOT NULL,
  `phase` varchar(16) NOT NULL CHECK (`phase` in ('build','cleanup')),
  `cursor_content_id` binary(16) DEFAULT NULL,
  PRIMARY KEY (`type_id`),
  KEY `type_id` (`type_id`,`base_version`),
  KEY `type_id_2` (`type_id`,`target_version`),
  CONSTRAINT `type_schema_updates_ibfk_1` FOREIGN KEY (`type_id`, `base_version`) REFERENCES `schema_versions` (`type_id`, `schema_version`),
  CONSTRAINT `type_schema_updates_ibfk_2` FOREIGN KEY (`type_id`, `target_version`) REFERENCES `schema_versions` (`type_id`, `schema_version`),
  CONSTRAINT `CONSTRAINT_1` CHECK (`target_version` = `base_version` + 1)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `user_field_editions` (
  `site_id` binary(16) NOT NULL,
  `user_id` binary(16) NOT NULL,
  `group_key` varbinary(64) NOT NULL,
  `version` bigint(20) NOT NULL CHECK (`version` > 0),
  `fields` longtext NOT NULL CHECK (json_valid(`fields`)),
  PRIMARY KEY (`site_id`,`user_id`,`group_key`),
  KEY `user_field_editions_group_idx` (`site_id`,`group_key`,`user_id`),
  CONSTRAINT `user_field_editions_ibfk_1` FOREIGN KEY (`site_id`, `user_id`) REFERENCES `site_users` (`site_id`, `user_id`),
  CONSTRAINT `user_field_editions_ibfk_2` FOREIGN KEY (`site_id`, `group_key`) REFERENCES `user_field_groups` (`site_id`, `group_key`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `user_field_groups` (
  `site_id` binary(16) NOT NULL,
  `group_key` varbinary(64) NOT NULL,
  `title` varchar(160) NOT NULL,
  `version` bigint(20) NOT NULL CHECK (`version` > 0),
  `definition` longtext NOT NULL CHECK (json_valid(`definition`)),
  PRIMARY KEY (`site_id`,`group_key`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `user_sessions` (
  `site_id` binary(16) NOT NULL,
  `user_id` binary(16) NOT NULL,
  `token_digest` binary(32) NOT NULL,
  `credential_version` bigint(20) NOT NULL CHECK (`credential_version` > 0),
  `expires_at` datetime(6) NOT NULL,
  PRIMARY KEY (`site_id`,`token_digest`),
  KEY `user_sessions_user` (`site_id`,`user_id`),
  KEY `user_sessions_user_expiry` (`site_id`,`user_id`,`expires_at`),
  CONSTRAINT `user_sessions_ibfk_1` FOREIGN KEY (`site_id`, `user_id`) REFERENCES `site_users` (`site_id`, `user_id`) ON DELETE CASCADE
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `wordpress_event_feed_identities` (
  `site_id` binary(16) NOT NULL,
  `host_id` binary(16) NOT NULL,
  `content_id` binary(16) NOT NULL,
  `rss_guid` varbinary(2048) NOT NULL,
  `rss_permalink` tinyint(1) NOT NULL CHECK (`rss_permalink` in (1,0)),
  `atom_id` varbinary(2048) NOT NULL,
  PRIMARY KEY (`content_id`,`site_id`,`host_id`),
  UNIQUE KEY `site_id` (`site_id`,`host_id`,`rss_guid`),
  UNIQUE KEY `site_id_2` (`site_id`,`host_id`,`atom_id`),
  CONSTRAINT `wordpress_event_feed_identities_ibfk_1` FOREIGN KEY (`site_id`, `host_id`) REFERENCES `wordpress_event_feed_imports` (`site_id`, `host_id`),
  CONSTRAINT `wordpress_event_feed_identities_ibfk_2` FOREIGN KEY (`content_id`, `site_id`) REFERENCES `content_items` (`content_id`, `site_id`),
  CONSTRAINT `wordpress_event_feed_identities_ibfk_3` FOREIGN KEY (`content_id`) REFERENCES `wordpress_import_items` (`content_id`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `wordpress_event_feed_imports` (
  `site_id` binary(16) NOT NULL,
  `host_id` binary(16) NOT NULL,
  `type_id` binary(16) NOT NULL,
  `source_key` varbinary(128) NOT NULL,
  `atom_feed_id` varbinary(2048) NOT NULL,
  `field_map` longtext NOT NULL CHECK (json_valid(`field_map`)),
  PRIMARY KEY (`site_id`,`host_id`),
  KEY `type_id` (`type_id`,`site_id`),
  CONSTRAINT `wordpress_event_feed_imports_ibfk_1` FOREIGN KEY (`type_id`, `site_id`) REFERENCES `content_types` (`type_id`, `site_id`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `wordpress_feed_identities` (
  `site_id` binary(16) NOT NULL,
  `host_id` binary(16) NOT NULL,
  `content_id` binary(16) NOT NULL,
  `rss_guid` varbinary(2048) NOT NULL CHECK (octet_length(`rss_guid`) > 0),
  `rss_permalink` tinyint(1) NOT NULL CHECK (`rss_permalink` in (0,1)),
  `atom_id` varbinary(2048) NOT NULL CHECK (octet_length(`atom_id`) > 0),
  PRIMARY KEY (`content_id`,`site_id`,`host_id`),
  UNIQUE KEY `site_id` (`site_id`,`host_id`,`rss_guid`),
  UNIQUE KEY `site_id_2` (`site_id`,`host_id`,`atom_id`),
  CONSTRAINT `wordpress_feed_identities_ibfk_1` FOREIGN KEY (`site_id`, `host_id`) REFERENCES `wordpress_feed_imports` (`site_id`, `host_id`),
  CONSTRAINT `wordpress_feed_identities_ibfk_2` FOREIGN KEY (`content_id`, `site_id`) REFERENCES `content_items` (`content_id`, `site_id`),
  CONSTRAINT `wordpress_feed_identities_ibfk_3` FOREIGN KEY (`content_id`) REFERENCES `wordpress_import_items` (`content_id`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `wordpress_feed_imports` (
  `site_id` binary(16) NOT NULL,
  `host_id` binary(16) NOT NULL,
  `type_id` binary(16) NOT NULL,
  `source_key` varbinary(128) NOT NULL,
  `atom_feed_id` varbinary(2048) NOT NULL CHECK (octet_length(`atom_feed_id`) > 0),
  PRIMARY KEY (`site_id`,`host_id`),
  KEY `type_id` (`type_id`,`site_id`),
  CONSTRAINT `wordpress_feed_imports_ibfk_1` FOREIGN KEY (`type_id`, `site_id`) REFERENCES `content_types` (`type_id`, `site_id`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `wordpress_import_items` (
  `site_id` binary(16) NOT NULL,
  `source_key` varbinary(128) NOT NULL,
  `external_id` bigint(20) NOT NULL CHECK (`external_id` > 0),
  `group_key` varbinary(128) NOT NULL,
  `content_id` binary(16) NOT NULL,
  `fingerprint` binary(32) NOT NULL,
  `draft_revision` bigint(20) NOT NULL CHECK (`draft_revision` > 0),
  `content_version` bigint(20) NOT NULL CHECK (`content_version` > 0),
  `seo_provider` varchar(9) NOT NULL DEFAULT '',
  `convert_lists` tinyint(1) NOT NULL DEFAULT 0,
  `list_revision` bigint(20) DEFAULT NULL,
  `seo_focus_version` bigint(20) DEFAULT NULL CHECK (`seo_focus_version` > 0),
  PRIMARY KEY (`site_id`,`source_key`,`external_id`),
  UNIQUE KEY `content_id` (`content_id`),
  KEY `content_id_2` (`content_id`,`site_id`),
  KEY `wordpress_list_revision_fk` (`content_id`,`list_revision`),
  CONSTRAINT `wordpress_import_items_ibfk_1` FOREIGN KEY (`content_id`, `site_id`) REFERENCES `content_items` (`content_id`, `site_id`),
  CONSTRAINT `wordpress_list_revision_fk` FOREIGN KEY (`content_id`, `list_revision`) REFERENCES `article_revisions` (`content_id`, `revision`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `wordpress_revision_attribution` (
  `content_id` binary(16) NOT NULL,
  `revision` bigint(20) NOT NULL,
  `author_id` binary(16) DEFAULT NULL,
  `source_published_at` datetime(6) DEFAULT NULL,
  PRIMARY KEY (`content_id`,`revision`),
  CONSTRAINT `wordpress_revision_attribution_ibfk_1` FOREIGN KEY (`content_id`, `revision`) REFERENCES `article_revisions` (`content_id`, `revision`) ON DELETE CASCADE,
  CONSTRAINT `CONSTRAINT_1` CHECK (`author_id` is not null or `source_published_at` is not null)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

SET FOREIGN_KEY_CHECKS=1;

INSERT INTO module_states (module_id, enabled) VALUES ('core.content', TRUE), ('library.resource-tools', TRUE);
