-- Pressprout core schema baseline. It replaces migrations 1 through 317, so a new database
-- starts at version 317 and later migrations follow from 318. It was generated from the
-- schema the old chain produced on MySQL 8.4; the squash commit records the proof that both
-- give the same schema on every supported engine version.

SET FOREIGN_KEY_CHECKS=0;

CREATE TABLE `analytics_article_days` (
  `site_id` binary(16) NOT NULL,
  `utc_day` int NOT NULL,
  `host_id` binary(16) NOT NULL,
  `content_id` binary(16) NOT NULL,
  `locale` varbinary(35) NOT NULL,
  `views` bigint NOT NULL,
  PRIMARY KEY (`site_id`,`utc_day`,`host_id`,`content_id`),
  UNIQUE KEY `site_id` (`site_id`,`content_id`,`utc_day`,`host_id`),
  CONSTRAINT `analytics_article_days_ibfk_1` FOREIGN KEY (`site_id`, `utc_day`, `host_id`) REFERENCES `analytics_days` (`site_id`, `utc_day`, `host_id`) ON DELETE CASCADE,
  CONSTRAINT `analytics_article_days_chk_1` CHECK ((`views` > 0))
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `analytics_days` (
  `site_id` binary(16) NOT NULL,
  `utc_day` int NOT NULL,
  `host_id` binary(16) NOT NULL,
  `views` bigint NOT NULL DEFAULT '0',
  `referred_views` bigint NOT NULL DEFAULT '0',
  `direct_views` bigint NOT NULL DEFAULT '0',
  `internal_views` bigint NOT NULL DEFAULT '0',
  `other_referrer_views` bigint NOT NULL DEFAULT '0',
  `searches` bigint NOT NULL DEFAULT '0',
  `empty_searches` bigint NOT NULL DEFAULT '0',
  `other_searches` bigint NOT NULL DEFAULT '0',
  `bot_requests` bigint NOT NULL DEFAULT '0',
  `listing_views` bigint NOT NULL DEFAULT '0',
  `search_views` bigint NOT NULL DEFAULT '0',
  `social_views` bigint NOT NULL DEFAULT '0',
  PRIMARY KEY (`site_id`,`utc_day`,`host_id`),
  CONSTRAINT `analytics_days_chk_1` CHECK ((`views` >= 0)),
  CONSTRAINT `analytics_days_chk_10` CHECK ((`listing_views` >= 0)),
  CONSTRAINT `analytics_days_chk_11` CHECK ((`search_views` >= 0)),
  CONSTRAINT `analytics_days_chk_12` CHECK ((`social_views` >= 0)),
  CONSTRAINT `analytics_days_chk_2` CHECK ((`referred_views` >= 0)),
  CONSTRAINT `analytics_days_chk_3` CHECK ((`direct_views` >= 0)),
  CONSTRAINT `analytics_days_chk_4` CHECK ((`internal_views` >= 0)),
  CONSTRAINT `analytics_days_chk_5` CHECK ((`other_referrer_views` >= 0)),
  CONSTRAINT `analytics_days_chk_6` CHECK ((`searches` >= 0)),
  CONSTRAINT `analytics_days_chk_7` CHECK ((`empty_searches` >= 0)),
  CONSTRAINT `analytics_days_chk_8` CHECK ((`other_searches` >= 0)),
  CONSTRAINT `analytics_days_chk_9` CHECK ((`bot_requests` >= 0))
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `analytics_listing_days` (
  `site_id` binary(16) NOT NULL,
  `utc_day` int NOT NULL,
  `host_id` binary(16) NOT NULL,
  `listing_kind` varbinary(16) NOT NULL,
  `listing_ref` varbinary(129) NOT NULL,
  `locale` varbinary(35) NOT NULL,
  `views` bigint NOT NULL,
  PRIMARY KEY (`site_id`,`utc_day`,`host_id`,`listing_kind`,`listing_ref`,`locale`),
  CONSTRAINT `analytics_listing_days_ibfk_1` FOREIGN KEY (`site_id`, `utc_day`, `host_id`) REFERENCES `analytics_days` (`site_id`, `utc_day`, `host_id`) ON DELETE CASCADE,
  CONSTRAINT `analytics_listing_days_chk_1` CHECK ((`listing_kind` in ('home','archive','posts','type','term'))),
  CONSTRAINT `analytics_listing_days_chk_2` CHECK ((`views` > 0))
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `analytics_referrer_days` (
  `site_id` binary(16) NOT NULL,
  `utc_day` int NOT NULL,
  `host_id` binary(16) NOT NULL,
  `referrer_host` varbinary(253) NOT NULL,
  `views` bigint NOT NULL,
  PRIMARY KEY (`site_id`,`utc_day`,`host_id`,`referrer_host`),
  CONSTRAINT `analytics_referrer_days_ibfk_1` FOREIGN KEY (`site_id`, `utc_day`, `host_id`) REFERENCES `analytics_days` (`site_id`, `utc_day`, `host_id`) ON DELETE CASCADE,
  CONSTRAINT `analytics_referrer_days_chk_1` CHECK ((`referrer_host` <> '')),
  CONSTRAINT `analytics_referrer_days_chk_2` CHECK ((`views` > 0))
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `analytics_search_days` (
  `site_id` binary(16) NOT NULL,
  `utc_day` int NOT NULL,
  `host_id` binary(16) NOT NULL,
  `locale` varbinary(35) NOT NULL,
  `term` varbinary(256) NOT NULL,
  `searches` bigint NOT NULL,
  `empty_searches` bigint NOT NULL,
  PRIMARY KEY (`site_id`,`utc_day`,`host_id`,`locale`,`term`),
  CONSTRAINT `analytics_search_days_ibfk_1` FOREIGN KEY (`site_id`, `utc_day`, `host_id`) REFERENCES `analytics_days` (`site_id`, `utc_day`, `host_id`) ON DELETE CASCADE,
  CONSTRAINT `analytics_search_days_chk_1` CHECK ((`term` <> '')),
  CONSTRAINT `analytics_search_days_chk_2` CHECK ((`searches` > 0)),
  CONSTRAINT `analytics_search_days_chk_3` CHECK ((`empty_searches` >= 0)),
  CONSTRAINT `analytics_search_days_chk_4` CHECK ((`empty_searches` <= `searches`))
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `analytics_settings` (
  `site_id` binary(16) NOT NULL,
  `enabled` tinyint(1) NOT NULL,
  `settings_version` bigint NOT NULL,
  `updated_at` datetime(6) NOT NULL,
  `not_found_monitor` tinyint(1) NOT NULL DEFAULT '1',
  PRIMARY KEY (`site_id`),
  CONSTRAINT `analytics_settings_chk_1` CHECK ((`settings_version` > 0))
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `article_password_policies` (
  `site_id` binary(16) NOT NULL,
  `content_id` binary(16) NOT NULL,
  `host_id` binary(16) NOT NULL,
  `canonical_path` varbinary(512) NOT NULL,
  `revision` bigint NOT NULL,
  `publication_generation` bigint NOT NULL,
  `verifier` varbinary(255) NOT NULL,
  `signing_key` varbinary(32) NOT NULL,
  PRIMARY KEY (`site_id`,`content_id`),
  KEY `content_id` (`content_id`,`site_id`),
  CONSTRAINT `article_password_policies_ibfk_1` FOREIGN KEY (`content_id`, `site_id`) REFERENCES `content_items` (`content_id`, `site_id`) ON DELETE CASCADE,
  CONSTRAINT `article_password_policies_chk_1` CHECK ((length(`canonical_path`) > 0)),
  CONSTRAINT `article_password_policies_chk_2` CHECK ((`revision` > 0)),
  CONSTRAINT `article_password_policies_chk_3` CHECK ((`publication_generation` > 0)),
  CONSTRAINT `article_password_policies_chk_4` CHECK ((length(`verifier`) > 0)),
  CONSTRAINT `article_password_policies_chk_5` CHECK ((length(`signing_key`) = 32))
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `article_quality_policies` (
  `site_id` binary(16) NOT NULL,
  `content_id` binary(16) NOT NULL,
  `version` bigint NOT NULL,
  `review_due_at` datetime(6) DEFAULT NULL,
  `source_content_id` binary(16) DEFAULT NULL,
  `source_revision` bigint DEFAULT NULL,
  PRIMARY KEY (`site_id`,`content_id`),
  KEY `content_id` (`content_id`,`site_id`),
  KEY `source_content_id` (`source_content_id`,`site_id`),
  KEY `source_content_id_2` (`source_content_id`,`source_revision`),
  CONSTRAINT `article_quality_policies_ibfk_1` FOREIGN KEY (`content_id`, `site_id`) REFERENCES `content_items` (`content_id`, `site_id`),
  CONSTRAINT `article_quality_policies_ibfk_2` FOREIGN KEY (`source_content_id`, `site_id`) REFERENCES `content_items` (`content_id`, `site_id`),
  CONSTRAINT `article_quality_policies_ibfk_3` FOREIGN KEY (`source_content_id`, `source_revision`) REFERENCES `article_revisions` (`content_id`, `revision`),
  CONSTRAINT `article_quality_policies_chk_1` CHECK ((`version` > 0)),
  CONSTRAINT `article_quality_policies_chk_2` CHECK ((((`source_content_id` is null) and (`source_revision` is null)) or ((`source_content_id` is not null) and (`source_revision` is not null) and (`source_revision` > 0) and (`source_content_id` <> `content_id`))))
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `article_redirect_removals` (
  `site_id` binary(16) NOT NULL,
  `host_id` binary(16) NOT NULL,
  `normalized_path` varbinary(512) NOT NULL,
  PRIMARY KEY (`site_id`,`host_id`,`normalized_path`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `article_revisions` (
  `content_id` binary(16) NOT NULL,
  `revision` bigint NOT NULL,
  `type_id` binary(16) NOT NULL,
  `schema_version` bigint NOT NULL,
  `title` varchar(1024) NOT NULL,
  `slug` varchar(512) NOT NULL,
  `body` longtext NOT NULL,
  `fields` json NOT NULL,
  `editor_id` binary(16) NOT NULL,
  `created_at` datetime(6) NOT NULL,
  `layout_key` varchar(64) DEFAULT NULL,
  `featured_image_version_id` binary(16) DEFAULT NULL,
  `has_public_article_links` tinyint(1) NOT NULL DEFAULT '0',
  `module_overrides` text,
  PRIMARY KEY (`content_id`,`revision`),
  KEY `content_id` (`content_id`,`type_id`),
  KEY `type_id` (`type_id`,`schema_version`),
  CONSTRAINT `article_revisions_ibfk_1` FOREIGN KEY (`content_id`, `type_id`) REFERENCES `content_items` (`content_id`, `type_id`),
  CONSTRAINT `article_revisions_ibfk_2` FOREIGN KEY (`type_id`, `schema_version`) REFERENCES `schema_versions` (`type_id`, `schema_version`),
  CONSTRAINT `article_revisions_chk_1` CHECK ((`revision` > 0)),
  CONSTRAINT `article_revisions_chk_2` CHECK ((`schema_version` > 0))
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `article_seo_focus` (
  `site_id` binary(16) NOT NULL,
  `content_id` binary(16) NOT NULL,
  `version` bigint NOT NULL,
  `phrases` json NOT NULL,
  `related` json DEFAULT NULL,
  PRIMARY KEY (`site_id`,`content_id`),
  KEY `content_id` (`content_id`,`site_id`),
  CONSTRAINT `article_seo_focus_ibfk_1` FOREIGN KEY (`content_id`, `site_id`) REFERENCES `content_items` (`content_id`, `site_id`),
  CONSTRAINT `article_seo_focus_chk_1` CHECK ((`version` > 0)),
  CONSTRAINT `article_seo_focus_chk_2` CHECK (((json_type(`phrases`) = 'ARRAY') and (json_length(`phrases`) <= 6))),
  CONSTRAINT `article_seo_focus_chk_3` CHECK (((`related` is null) or ((json_type(`related`) = 'ARRAY') and (json_length(`related`) between 1 and 32))))
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `audit_entries` (
  `audit_id` binary(16) NOT NULL,
  `site_id` binary(16) NOT NULL,
  `content_id` binary(16) NOT NULL,
  `actor_id` binary(16) NOT NULL,
  `action` varchar(64) NOT NULL,
  `revision` bigint NOT NULL,
  `publication_generation` bigint NOT NULL,
  `created_at` datetime(6) NOT NULL,
  PRIMARY KEY (`audit_id`),
  KEY `content_id` (`content_id`,`site_id`),
  CONSTRAINT `audit_entries_ibfk_1` FOREIGN KEY (`content_id`, `site_id`) REFERENCES `content_items` (`content_id`, `site_id`),
  CONSTRAINT `audit_entries_chk_1` CHECK ((`revision` > 0)),
  CONSTRAINT `audit_entries_chk_2` CHECK ((`publication_generation` > 0))
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `block_patterns` (
  `site_id` binary(16) NOT NULL,
  `pattern_id` binary(16) NOT NULL,
  `title` varchar(200) NOT NULL,
  `block_types` varchar(2048) NOT NULL,
  `document` json NOT NULL,
  `created_by` binary(16) NOT NULL,
  `created_at` datetime(6) NOT NULL,
  `updated_at` datetime(6) NOT NULL,
  `version` bigint NOT NULL,
  PRIMARY KEY (`site_id`,`pattern_id`),
  KEY `block_patterns_creator` (`site_id`,`created_by`),
  CONSTRAINT `block_patterns_ibfk_1` FOREIGN KEY (`site_id`, `created_by`) REFERENCES `site_users` (`site_id`, `user_id`) ON DELETE CASCADE,
  CONSTRAINT `block_patterns_chk_1` CHECK ((`title` <> '')),
  CONSTRAINT `block_patterns_chk_2` CHECK ((`version` > 0)),
  CONSTRAINT `block_patterns_chk_3` CHECK ((`updated_at` >= `created_at`))
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `consent_policies` (
  `site_id` binary(16) NOT NULL,
  `epoch` varchar(64) NOT NULL,
  `policy_version` bigint NOT NULL,
  `policy_json` longtext NOT NULL,
  `created_at` datetime(6) NOT NULL,
  PRIMARY KEY (`site_id`,`epoch`,`policy_version`),
  CONSTRAINT `consent_policies_chk_1` CHECK ((`policy_version` > 0))
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `consent_receipts` (
  `site_id` binary(16) NOT NULL,
  `event_id` varchar(128) NOT NULL,
  `receipt_id` varchar(128) NOT NULL,
  `epoch` varchar(64) NOT NULL,
  `policy_version` bigint NOT NULL,
  `receipt_json` longtext NOT NULL,
  `received_at` datetime(6) NOT NULL,
  `expires_at` datetime(6) NOT NULL,
  PRIMARY KEY (`site_id`,`epoch`,`event_id`),
  UNIQUE KEY `site_id` (`site_id`,`receipt_id`),
  KEY `site_id_2` (`site_id`,`epoch`,`policy_version`),
  KEY `consent_receipts_expiry` (`site_id`,`expires_at`),
  CONSTRAINT `consent_receipts_ibfk_1` FOREIGN KEY (`site_id`, `epoch`, `policy_version`) REFERENCES `consent_policies` (`site_id`, `epoch`, `policy_version`),
  CONSTRAINT `consent_receipts_chk_1` CHECK ((`expires_at` > `received_at`))
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `consent_settings` (
  `site_id` binary(16) NOT NULL,
  `enabled` tinyint(1) NOT NULL,
  `notices_json` longtext NOT NULL,
  `choice_ttl_days` int NOT NULL,
  `receipt_retention_days` int NOT NULL,
  `services_json` longtext NOT NULL,
  `settings_version` bigint NOT NULL,
  `regional_policy_json` longtext,
  `vendors_json` longtext,
  PRIMARY KEY (`site_id`),
  CONSTRAINT `consent_settings_chk_1` CHECK ((`choice_ttl_days` between 1 and 730)),
  CONSTRAINT `consent_settings_chk_2` CHECK ((`receipt_retention_days` between 1 and 3650)),
  CONSTRAINT `consent_settings_chk_3` CHECK ((`settings_version` between 0 and 4503599627370494))
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `content_items` (
  `content_id` binary(16) NOT NULL,
  `site_id` binary(16) NOT NULL,
  `type_id` binary(16) NOT NULL,
  `locale` varbinary(35) NOT NULL,
  `translation_group_id` binary(16) NOT NULL,
  `owner_id` binary(16) NOT NULL,
  `draft_revision` bigint NOT NULL DEFAULT '0',
  `concurrency_version` bigint NOT NULL DEFAULT '1',
  `publication_generation` bigint NOT NULL DEFAULT '0',
  `trashed` tinyint(1) NOT NULL DEFAULT '0',
  PRIMARY KEY (`content_id`),
  UNIQUE KEY `content_id` (`content_id`,`type_id`),
  UNIQUE KEY `content_id_2` (`content_id`,`site_id`,`type_id`,`locale`),
  UNIQUE KEY `content_id_3` (`content_id`,`site_id`),
  UNIQUE KEY `site_id` (`site_id`,`translation_group_id`,`locale`),
  KEY `type_id` (`type_id`,`site_id`),
  KEY `translation_group_id` (`translation_group_id`,`site_id`,`type_id`),
  KEY `content_trash_idx` (`site_id`,`trashed`,`content_id`),
  CONSTRAINT `content_items_ibfk_1` FOREIGN KEY (`type_id`, `site_id`) REFERENCES `content_types` (`type_id`, `site_id`),
  CONSTRAINT `content_items_ibfk_2` FOREIGN KEY (`translation_group_id`, `site_id`, `type_id`) REFERENCES `translation_groups` (`translation_group_id`, `site_id`, `type_id`),
  CONSTRAINT `content_items_chk_1` CHECK ((`draft_revision` >= 0)),
  CONSTRAINT `content_items_chk_2` CHECK ((`concurrency_version` > 0)),
  CONSTRAINT `content_items_chk_3` CHECK ((`publication_generation` >= 0))
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `content_promotion_links` (
  `site_id` binary(16) NOT NULL,
  `source_site_id` binary(16) NOT NULL,
  `source_content_id` binary(16) NOT NULL,
  `target_content_id` binary(16) NOT NULL,
  `source_revision` bigint NOT NULL,
  `source_document` longtext NOT NULL,
  `override_paths` longtext NOT NULL,
  `detached` tinyint(1) NOT NULL DEFAULT '0',
  `source_kind` varbinary(16) NOT NULL DEFAULT 'site',
  PRIMARY KEY (`site_id`,`source_kind`,`source_site_id`,`source_content_id`),
  UNIQUE KEY `site_id` (`site_id`,`target_content_id`),
  KEY `target_content_id` (`target_content_id`,`site_id`),
  CONSTRAINT `content_promotion_links_ibfk_1` FOREIGN KEY (`target_content_id`, `site_id`) REFERENCES `content_items` (`content_id`, `site_id`),
  CONSTRAINT `content_promotion_links_chk_1` CHECK ((`source_revision` > 0)),
  CONSTRAINT `content_promotion_source_kind` CHECK ((`source_kind` in ('site','repository')))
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
  `revisions` bigint NOT NULL,
  `publication_generation` bigint NOT NULL,
  `audit_entries` bigint NOT NULL,
  `first_revision_at` datetime(6) DEFAULT NULL,
  `wordpress_source_key` varbinary(128) DEFAULT NULL,
  `wordpress_external_id` bigint DEFAULT NULL,
  `purged_at` datetime(6) NOT NULL,
  `source_kind` varbinary(16) DEFAULT NULL,
  `source_id` binary(16) DEFAULT NULL,
  `source_content_id` binary(16) DEFAULT NULL,
  `source_revision` bigint DEFAULT NULL,
  PRIMARY KEY (`site_id`,`content_id`),
  UNIQUE KEY `content_purge_repository_identity` (`site_id`,`source_kind`,`source_id`,`source_content_id`),
  KEY `content_purges_site_time_idx` (`site_id`,`purged_at`,`content_id`),
  CONSTRAINT `content_purge_repository_source` CHECK ((((`source_kind` is null) and (`source_id` is null) and (`source_content_id` is null) and (`source_revision` is null)) or ((`source_kind` is not null) and (`source_kind` = 'repository') and (`source_id` is not null) and (`source_id` <> 0x00000000000000000000000000000000) and (`source_content_id` is not null) and (`source_content_id` <> 0x00000000000000000000000000000000) and (`source_revision` is not null) and (`source_revision` > 0)))),
  CONSTRAINT `content_purges_chk_1` CHECK ((`revisions` >= 0)),
  CONSTRAINT `content_purges_chk_2` CHECK ((`publication_generation` >= 0)),
  CONSTRAINT `content_purges_chk_3` CHECK ((`audit_entries` >= 0)),
  CONSTRAINT `content_purges_chk_4` CHECK ((`wordpress_external_id` > 0))
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `content_quality_findings` (
  `site_id` binary(16) NOT NULL,
  `finding_id` binary(16) NOT NULL,
  `content_id` binary(16) NOT NULL,
  `rule` varbinary(32) NOT NULL,
  `occurrence` varbinary(256) NOT NULL,
  `target_path` varchar(1024) NOT NULL,
  `state` varchar(8) NOT NULL,
  `finding_version` bigint NOT NULL,
  `first_revision` bigint NOT NULL,
  `checked_revision` bigint NOT NULL,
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
  CONSTRAINT `content_quality_findings_chk_1` CHECK ((`state` in ('open','resolved'))),
  CONSTRAINT `content_quality_findings_chk_2` CHECK ((`finding_version` > 0)),
  CONSTRAINT `content_quality_findings_chk_3` CHECK ((`first_revision` > 0)),
  CONSTRAINT `content_quality_findings_chk_4` CHECK ((((`state` = 'open') and (`resolved_at` is null)) or ((`state` = 'resolved') and (`resolved_at` is not null)))),
  CONSTRAINT `content_quality_findings_chk_5` CHECK ((`checked_revision` >= `first_revision`))
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `content_quality_pending` (
  `site_id` binary(16) NOT NULL,
  `content_id` binary(16) NOT NULL,
  `saved_revision` bigint NOT NULL,
  `saved_version` bigint NOT NULL,
  `available_at` datetime(6) NOT NULL,
  `attempts` int NOT NULL,
  `lease_token` binary(16) DEFAULT NULL,
  `lease_actor` binary(16) DEFAULT NULL,
  PRIMARY KEY (`site_id`,`content_id`),
  KEY `content_id` (`content_id`,`site_id`),
  KEY `content_quality_pending_ready` (`site_id`,`available_at`,`content_id`),
  CONSTRAINT `content_quality_pending_ibfk_1` FOREIGN KEY (`content_id`, `site_id`) REFERENCES `content_items` (`content_id`, `site_id`),
  CONSTRAINT `content_quality_pending_chk_1` CHECK ((`saved_revision` > 0)),
  CONSTRAINT `content_quality_pending_chk_2` CHECK ((`saved_version` > 0)),
  CONSTRAINT `content_quality_pending_chk_3` CHECK ((`attempts` between 0 and 16)),
  CONSTRAINT `content_quality_pending_chk_4` CHECK (((`lease_token` is null) = (`lease_actor` is null)))
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `content_search_documents` (
  `content_id` binary(16) NOT NULL,
  `scope` varbinary(6) NOT NULL,
  `revision` bigint NOT NULL,
  `publication_generation` bigint NOT NULL,
  `terms_digest` binary(32) NOT NULL,
  `excerpt_indexed` tinyint(1) NOT NULL DEFAULT '0',
  `field_policy_version` bigint NOT NULL DEFAULT '0',
  `field_search_text` text,
  PRIMARY KEY (`content_id`,`scope`),
  KEY `content_id` (`content_id`,`revision`),
  CONSTRAINT `content_search_documents_ibfk_1` FOREIGN KEY (`content_id`, `revision`) REFERENCES `article_revisions` (`content_id`, `revision`) ON DELETE CASCADE,
  CONSTRAINT `content_search_documents_chk_1` CHECK ((`field_policy_version` >= 0)),
  CONSTRAINT `content_search_documents_scope_check` CHECK ((((`scope` = 'draft') and (`publication_generation` = 0)) or ((`scope` = 'public') and (`publication_generation` > 0))))
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `content_search_terms` (
  `content_id` binary(16) NOT NULL,
  `scope` varbinary(6) NOT NULL,
  `term` varbinary(256) NOT NULL,
  PRIMARY KEY (`content_id`,`scope`,`term`),
  KEY `content_search_terms_lookup_idx` (`scope`,`term`,`content_id`),
  CONSTRAINT `content_search_terms_ibfk_1` FOREIGN KEY (`content_id`, `scope`) REFERENCES `content_search_documents` (`content_id`, `scope`) ON DELETE CASCADE,
  CONSTRAINT `content_search_term_length_check` CHECK ((length(`term`) between 1 and 256))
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
  `version` bigint NOT NULL,
  `latest_generation` bigint NOT NULL,
  `accepted_generation` bigint NOT NULL,
  `consented_by` binary(16) NOT NULL,
  PRIMARY KEY (`site_id`,`content_id`),
  KEY `content_id` (`content_id`,`site_id`),
  KEY `site_id` (`site_id`,`consented_by`),
  CONSTRAINT `content_syndication_subscriptions_ibfk_1` FOREIGN KEY (`content_id`, `site_id`) REFERENCES `content_items` (`content_id`, `site_id`),
  CONSTRAINT `content_syndication_subscriptions_ibfk_2` FOREIGN KEY (`site_id`, `consented_by`) REFERENCES `site_users` (`site_id`, `user_id`),
  CONSTRAINT `content_syndication_subscriptions_chk_1` CHECK ((`version` > 0)),
  CONSTRAINT `content_syndication_subscriptions_chk_2` CHECK ((`latest_generation` > 0)),
  CONSTRAINT `content_syndication_subscriptions_chk_3` CHECK ((`accepted_generation` > 0))
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `content_syndication_updates` (
  `site_id` binary(16) NOT NULL,
  `content_id` binary(16) NOT NULL,
  `source_generation` bigint NOT NULL,
  `source_revision` bigint NOT NULL,
  `kind` varchar(10) NOT NULL,
  `state` varchar(16) NOT NULL,
  `payload` longtext NOT NULL,
  `fingerprint` varchar(64) NOT NULL,
  `decision_fingerprint` varchar(64) DEFAULT NULL,
  `submitted_by` binary(16) NOT NULL,
  `decided_by` binary(16) DEFAULT NULL,
  `receipt` longtext,
  PRIMARY KEY (`site_id`,`content_id`,`source_generation`),
  KEY `site_id` (`site_id`,`submitted_by`),
  KEY `site_id_2` (`site_id`,`decided_by`),
  CONSTRAINT `content_syndication_updates_ibfk_1` FOREIGN KEY (`site_id`, `content_id`) REFERENCES `content_syndication_subscriptions` (`site_id`, `content_id`),
  CONSTRAINT `content_syndication_updates_ibfk_2` FOREIGN KEY (`site_id`, `submitted_by`) REFERENCES `site_users` (`site_id`, `user_id`),
  CONSTRAINT `content_syndication_updates_ibfk_3` FOREIGN KEY (`site_id`, `decided_by`) REFERENCES `site_users` (`site_id`, `user_id`),
  CONSTRAINT `content_syndication_updates_chk_1` CHECK ((`source_generation` > 0)),
  CONSTRAINT `content_syndication_updates_chk_2` CHECK ((`source_revision` >= 0))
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
  CONSTRAINT `content_type_archives_chk_1` CHECK (((0 <> `enabled`) or (`slug` is null)))
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `content_type_settings` (
  `site_id` binary(16) NOT NULL,
  `type_id` binary(16) NOT NULL,
  `version` bigint NOT NULL,
  `settings` json NOT NULL,
  PRIMARY KEY (`site_id`,`type_id`),
  KEY `type_id` (`type_id`,`site_id`),
  CONSTRAINT `content_type_settings_ibfk_1` FOREIGN KEY (`type_id`, `site_id`) REFERENCES `content_types` (`type_id`, `site_id`) ON DELETE CASCADE,
  CONSTRAINT `content_type_settings_chk_1` CHECK ((`version` > 0))
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `content_types` (
  `type_id` binary(16) NOT NULL,
  `site_id` binary(16) NOT NULL,
  `namespace` varbinary(64) NOT NULL,
  `api_key` varbinary(64) NOT NULL,
  `label` varchar(255) NOT NULL,
  `active_schema_version` bigint NOT NULL,
  `provisioning_state` varchar(16) NOT NULL,
  PRIMARY KEY (`type_id`),
  UNIQUE KEY `site_id` (`site_id`,`namespace`,`api_key`),
  UNIQUE KEY `type_id` (`type_id`,`site_id`),
  CONSTRAINT `content_types_chk_1` CHECK ((`active_schema_version` > 0)),
  CONSTRAINT `content_types_chk_2` CHECK ((`provisioning_state` in ('pending','active','failed')))
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `dependency_generations` (
  `site_id` binary(16) NOT NULL,
  `scope` varbinary(64) NOT NULL,
  `scope_key` varbinary(128) NOT NULL,
  `generation` bigint NOT NULL,
  PRIMARY KEY (`site_id`,`scope`,`scope_key`),
  CONSTRAINT `dependency_generations_chk_1` CHECK ((`generation` > 0))
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `discussion_comments` (
  `site_id` binary(16) NOT NULL,
  `content_id` binary(16) NOT NULL,
  `comment_id` binary(16) NOT NULL,
  `parent_id` binary(16) DEFAULT NULL,
  `status` varbinary(16) NOT NULL,
  `kind` varbinary(16) NOT NULL,
  `author_name` text NOT NULL,
  `body` longtext NOT NULL,
  `created_at` datetime(6) NOT NULL,
  `version` bigint NOT NULL,
  `locally_moderated` tinyint(1) NOT NULL DEFAULT '0',
  `source_key` varbinary(128) DEFAULT NULL,
  `source_post_id` bigint DEFAULT NULL,
  `source_comment_id` bigint DEFAULT NULL,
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
  CONSTRAINT `discussion_comments_chk_1` CHECK ((`status` in ('approved','pending','trash','spam','post_trashed'))),
  CONSTRAINT `discussion_comments_chk_2` CHECK ((`kind` in ('comment','pingback','trackback'))),
  CONSTRAINT `discussion_comments_chk_3` CHECK ((`version` > 0)),
  CONSTRAINT `discussion_comments_chk_4` CHECK (((`parent_id` is null) or (`parent_id` <> `comment_id`))),
  CONSTRAINT `discussion_comments_chk_5` CHECK ((((`source_key` is null) and (`source_post_id` is null) and (`source_comment_id` is null) and (`source_fingerprint` is null)) or ((`source_key` is not null) and (`source_post_id` is not null) and (`source_post_id` > 0) and (`source_comment_id` is not null) and (`source_comment_id` > 0) and (`source_fingerprint` is not null))))
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `discussion_moderation_audit` (
  `site_id` binary(16) NOT NULL,
  `content_id` binary(16) NOT NULL,
  `comment_id` binary(16) NOT NULL,
  `version` bigint NOT NULL,
  `actor_id` binary(16) NOT NULL,
  `previous_status` varbinary(16) NOT NULL,
  `status` varbinary(16) NOT NULL,
  `created_at` datetime(6) NOT NULL,
  PRIMARY KEY (`site_id`,`content_id`,`comment_id`,`version`),
  CONSTRAINT `discussion_moderation_audit_ibfk_1` FOREIGN KEY (`site_id`, `content_id`, `comment_id`) REFERENCES `discussion_comments` (`site_id`, `content_id`, `comment_id`),
  CONSTRAINT `discussion_moderation_audit_chk_1` CHECK ((`version` > 1)),
  CONSTRAINT `discussion_moderation_audit_chk_2` CHECK ((`previous_status` in ('approved','pending','trash','spam','post_trashed'))),
  CONSTRAINT `discussion_moderation_audit_chk_3` CHECK ((`status` in ('approved','pending','trash','spam')))
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `discussion_policies` (
  `site_id` binary(16) NOT NULL,
  `content_id` binary(16) NOT NULL,
  `comments_open` tinyint(1) NOT NULL,
  `version` bigint NOT NULL DEFAULT '1',
  `editorial_override` tinyint(1) NOT NULL DEFAULT '0',
  PRIMARY KEY (`site_id`,`content_id`),
  KEY `content_id` (`content_id`,`site_id`),
  CONSTRAINT `discussion_policies_ibfk_1` FOREIGN KEY (`content_id`, `site_id`) REFERENCES `content_items` (`content_id`, `site_id`),
  CONSTRAINT `discussion_policies_chk_1` CHECK ((`version` > 0))
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `discussion_policy_audit` (
  `site_id` binary(16) NOT NULL,
  `content_id` binary(16) NOT NULL,
  `version` bigint NOT NULL,
  `actor_id` binary(16) NOT NULL,
  `previous_comments_open` tinyint(1) NOT NULL,
  `comments_open` tinyint(1) NOT NULL,
  `created_at` datetime(6) NOT NULL,
  PRIMARY KEY (`site_id`,`content_id`,`version`),
  CONSTRAINT `discussion_policy_audit_ibfk_1` FOREIGN KEY (`site_id`, `content_id`) REFERENCES `discussion_policies` (`site_id`, `content_id`),
  CONSTRAINT `discussion_policy_audit_chk_1` CHECK ((`version` > 0))
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `discussion_submission_limits` (
  `site_id` binary(16) NOT NULL,
  `window_start` bigint NOT NULL,
  `bucket_key` binary(32) NOT NULL,
  `bucket_counts` varbinary(4096) NOT NULL,
  `total` int NOT NULL,
  `client_limit` smallint NOT NULL DEFAULT '5',
  `site_limit` int NOT NULL DEFAULT '120',
  `policy_version` bigint NOT NULL DEFAULT '0',
  PRIMARY KEY (`site_id`),
  CONSTRAINT `discussion_submission_limits_chk_1` CHECK ((length(`bucket_counts`) = 4096)),
  CONSTRAINT `discussion_submission_limits_chk_2` CHECK (((`total` >= 0) and (`total` <= 100000))),
  CONSTRAINT `discussion_submission_limits_chk_3` CHECK ((`client_limit` between 1 and 255)),
  CONSTRAINT `discussion_submission_limits_chk_4` CHECK ((`policy_version` >= 0)),
  CONSTRAINT `discussion_submission_limits_chk_5` CHECK (((`site_limit` >= `client_limit`) and (`site_limit` <= 100000)))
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
  `docs_revision` bigint NOT NULL,
  `facts_digest` varchar(64) NOT NULL,
  `source_document` longtext,
  `override_paths` longtext,
  `purged` tinyint(1) NOT NULL DEFAULT '0',
  PRIMARY KEY (`site_id`,`software_release`,`topic_id`,`locale`),
  UNIQUE KEY `site_id` (`site_id`,`content_id`),
  CONSTRAINT `documentation_import_editions_ibfk_1` FOREIGN KEY (`site_id`, `software_release`) REFERENCES `documentation_import_releases` (`site_id`, `software_release`),
  CONSTRAINT `documentation_import_editions_chk_1` CHECK ((`docs_revision` > 0)),
  CONSTRAINT `documentation_import_editions_chk_2` CHECK ((((0 <> `purged`) and (`source_document` is null) and (`override_paths` is null)) or ((0 = `purged`) and (`source_document` is not null) and (`override_paths` is not null))))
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
  `docs_revision` bigint NOT NULL,
  `bundle_digest` varchar(64) NOT NULL,
  `source_commit` varchar(40) NOT NULL,
  `generation` bigint NOT NULL,
  PRIMARY KEY (`site_id`,`software_release`),
  KEY `type_id` (`type_id`,`site_id`),
  CONSTRAINT `documentation_import_releases_ibfk_1` FOREIGN KEY (`type_id`, `site_id`) REFERENCES `content_types` (`type_id`, `site_id`),
  CONSTRAINT `documentation_import_releases_chk_1` CHECK ((`docs_revision` > 0)),
  CONSTRAINT `documentation_import_releases_chk_2` CHECK ((`generation` > 0))
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `download_account_usage` (
  `site_id` binary(16) NOT NULL,
  `package_id` binary(16) NOT NULL,
  `account_id` binary(16) NOT NULL,
  `downloads_used` bigint NOT NULL DEFAULT '0',
  PRIMARY KEY (`site_id`,`package_id`,`account_id`),
  KEY `site_id` (`site_id`,`account_id`),
  CONSTRAINT `download_account_usage_ibfk_1` FOREIGN KEY (`site_id`, `package_id`) REFERENCES `download_packages` (`site_id`, `package_id`),
  CONSTRAINT `download_account_usage_ibfk_2` FOREIGN KEY (`site_id`, `account_id`) REFERENCES `site_users` (`site_id`, `user_id`),
  CONSTRAINT `download_account_usage_chk_1` CHECK ((`downloads_used` >= 0))
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `download_audit` (
  `site_id` binary(16) NOT NULL,
  `audit_id` binary(16) NOT NULL,
  `package_id` binary(16) NOT NULL,
  `grant_id` binary(16) DEFAULT NULL,
  `event_name` varchar(24) NOT NULL,
  `range_requested` tinyint(1) NOT NULL,
  `status_code` int DEFAULT NULL,
  `bytes_written` bigint DEFAULT NULL,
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
  `generation` bigint NOT NULL,
  `request_digest` char(64) NOT NULL,
  `token_digest` char(64) NOT NULL,
  `expires_at` datetime(6) NOT NULL,
  `revoked` tinyint(1) NOT NULL,
  `download_limit` bigint NOT NULL DEFAULT '0',
  `downloads_used` bigint NOT NULL DEFAULT '0',
  `account_id` binary(16) DEFAULT NULL,
  PRIMARY KEY (`site_id`,`grant_id`),
  UNIQUE KEY `site_id` (`site_id`,`package_id`,`request_digest`),
  UNIQUE KEY `download_grants_terms_scope` (`site_id`,`package_id`,`grant_id`),
  KEY `site_id_2` (`site_id`,`package_id`,`version_id`),
  KEY `download_grant_account_fk` (`site_id`,`account_id`),
  CONSTRAINT `download_grant_account_fk` FOREIGN KEY (`site_id`, `account_id`) REFERENCES `site_users` (`site_id`, `user_id`),
  CONSTRAINT `download_grants_ibfk_1` FOREIGN KEY (`site_id`, `package_id`, `version_id`) REFERENCES `download_package_files` (`site_id`, `package_id`, `version_id`),
  CONSTRAINT `download_grants_chk_1` CHECK ((`generation` > 0))
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `download_package_files` (
  `site_id` binary(16) NOT NULL,
  `package_id` binary(16) NOT NULL,
  `version_id` binary(16) NOT NULL,
  `notes` varchar(4096) NOT NULL DEFAULT '',
  `notes_revision` bigint NOT NULL DEFAULT '0',
  PRIMARY KEY (`site_id`,`package_id`,`version_id`),
  KEY `site_id` (`site_id`,`version_id`),
  CONSTRAINT `download_package_files_ibfk_1` FOREIGN KEY (`site_id`, `package_id`) REFERENCES `download_packages` (`site_id`, `package_id`),
  CONSTRAINT `download_package_files_ibfk_2` FOREIGN KEY (`site_id`, `version_id`) REFERENCES `private_file_versions` (`site_id`, `version_id`),
  CONSTRAINT `download_package_files_chk_1` CHECK ((length(`notes`) <= 4096)),
  CONSTRAINT `download_package_files_chk_2` CHECK ((`notes_revision` >= 0))
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `download_package_passwords` (
  `site_id` binary(16) NOT NULL,
  `package_id` binary(16) NOT NULL,
  `version` bigint NOT NULL,
  `verifier` varchar(255) DEFAULT NULL,
  `signing_key` varbinary(32) DEFAULT NULL,
  PRIMARY KEY (`site_id`,`package_id`),
  CONSTRAINT `download_package_passwords_ibfk_1` FOREIGN KEY (`site_id`, `package_id`) REFERENCES `download_packages` (`site_id`, `package_id`),
  CONSTRAINT `download_package_passwords_chk_1` CHECK ((`version` > 0)),
  CONSTRAINT `download_package_passwords_chk_2` CHECK ((((`verifier` is null) and (`signing_key` is null)) or ((`verifier` is not null) and (`signing_key` is not null) and (length(`signing_key`) = 32))))
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `download_package_terms` (
  `site_id` binary(16) NOT NULL,
  `package_id` binary(16) NOT NULL,
  `version` bigint NOT NULL,
  `terms_text` text NOT NULL,
  PRIMARY KEY (`site_id`,`package_id`,`version`),
  CONSTRAINT `download_package_terms_ibfk_1` FOREIGN KEY (`site_id`, `package_id`) REFERENCES `download_packages` (`site_id`, `package_id`),
  CONSTRAINT `download_package_terms_chk_1` CHECK ((`version` > 0)),
  CONSTRAINT `download_package_terms_chk_2` CHECK ((length(`terms_text`) <= 16384))
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `download_packages` (
  `site_id` binary(16) NOT NULL,
  `package_id` binary(16) NOT NULL,
  `label` varchar(255) NOT NULL,
  `content_id` binary(16) DEFAULT NULL,
  `publication_generation` bigint DEFAULT NULL,
  `expires_at` datetime(6) DEFAULT NULL,
  `generation` bigint NOT NULL,
  `grant_quota` bigint NOT NULL,
  `grants_issued` bigint NOT NULL,
  `revoked` tinyint(1) NOT NULL,
  `terms_version` bigint NOT NULL DEFAULT '0',
  `terms_required` tinyint(1) NOT NULL DEFAULT '0',
  `download_limit` bigint NOT NULL DEFAULT '0',
  `account_download_limit` bigint NOT NULL DEFAULT '0',
  `revision` bigint NOT NULL DEFAULT '1',
  PRIMARY KEY (`site_id`,`package_id`),
  KEY `content_id` (`content_id`,`site_id`),
  CONSTRAINT `download_packages_ibfk_1` FOREIGN KEY (`content_id`, `site_id`) REFERENCES `content_items` (`content_id`, `site_id`),
  CONSTRAINT `download_packages_chk_1` CHECK ((`generation` > 0)),
  CONSTRAINT `download_packages_chk_2` CHECK ((`grant_quota` >= 0)),
  CONSTRAINT `download_packages_chk_3` CHECK ((`grants_issued` >= 0)),
  CONSTRAINT `download_packages_chk_4` CHECK ((((`content_id` is null) and (`publication_generation` is null)) or ((`content_id` is not null) and (`publication_generation` is not null) and (`publication_generation` > 0)))),
  CONSTRAINT `download_packages_chk_5` CHECK ((`terms_version` >= 0)),
  CONSTRAINT `download_packages_chk_6` CHECK ((`revision` > 0))
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `download_terms_acceptances` (
  `site_id` binary(16) NOT NULL,
  `package_id` binary(16) NOT NULL,
  `grant_id` binary(16) NOT NULL,
  `version` bigint NOT NULL,
  `accepted_at` datetime(6) NOT NULL,
  PRIMARY KEY (`site_id`,`package_id`,`version`,`grant_id`),
  KEY `site_id` (`site_id`,`package_id`,`grant_id`),
  CONSTRAINT `download_terms_acceptances_ibfk_1` FOREIGN KEY (`site_id`, `package_id`, `grant_id`) REFERENCES `download_grants` (`site_id`, `package_id`, `grant_id`),
  CONSTRAINT `download_terms_acceptances_ibfk_2` FOREIGN KEY (`site_id`, `package_id`, `version`) REFERENCES `download_package_terms` (`site_id`, `package_id`, `version`),
  CONSTRAINT `download_terms_acceptances_chk_1` CHECK ((`version` > 0))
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
  `receipt` longtext,
  PRIMARY KEY (`site_id`,`campaign_id`),
  KEY `site_id` (`site_id`,`proposer_id`),
  KEY `site_id_2` (`site_id`,`publisher_id`),
  CONSTRAINT `editorial_campaigns_ibfk_1` FOREIGN KEY (`site_id`, `proposer_id`) REFERENCES `site_users` (`site_id`, `user_id`),
  CONSTRAINT `editorial_campaigns_ibfk_2` FOREIGN KEY (`site_id`, `publisher_id`) REFERENCES `site_users` (`site_id`, `user_id`),
  CONSTRAINT `editorial_campaigns_chk_1` CHECK ((((`publisher_id` is null) and (`authorized_at` is null) and (`receipt` is null)) or ((`publisher_id` is not null) and (`authorized_at` is not null) and (`receipt` is not null))))
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `editorial_mcp_connections` (
  `site_id` binary(16) NOT NULL,
  `actor_id` binary(16) NOT NULL,
  `content_id` binary(16) NOT NULL,
  `connection_id` binary(16) NOT NULL,
  `token_digest` binary(32) NOT NULL,
  `session_digest` binary(32) NOT NULL,
  `content_version` bigint NOT NULL,
  `draft_revision` bigint NOT NULL,
  `share_text` tinyint(1) NOT NULL,
  `share_seo` tinyint(1) NOT NULL,
  `share_media` tinyint(1) NOT NULL,
  `expires_at` datetime(6) NOT NULL,
  `proposal` text,
  `share_artwork` tinyint(1) NOT NULL DEFAULT '0',
  `artwork_decision` varchar(9) NOT NULL DEFAULT '',
  PRIMARY KEY (`site_id`,`actor_id`,`content_id`),
  UNIQUE KEY `connection_id` (`connection_id`),
  UNIQUE KEY `site_id` (`site_id`,`token_digest`),
  KEY `content_id` (`content_id`,`site_id`),
  KEY `editorial_mcp_expiry` (`site_id`,`expires_at`,`connection_id`),
  CONSTRAINT `editorial_mcp_connections_ibfk_1` FOREIGN KEY (`site_id`, `actor_id`) REFERENCES `site_users` (`site_id`, `user_id`) ON DELETE CASCADE,
  CONSTRAINT `editorial_mcp_connections_ibfk_2` FOREIGN KEY (`content_id`, `site_id`) REFERENCES `content_items` (`content_id`, `site_id`) ON DELETE CASCADE,
  CONSTRAINT `editorial_mcp_artwork_decision` CHECK (((`artwork_decision` = '') or ((0 <> `share_artwork`) and (`proposal` is not null) and (`artwork_decision` in ('approved','dismissed'))))),
  CONSTRAINT `editorial_mcp_connections_chk_1` CHECK ((length(`token_digest`) = 32)),
  CONSTRAINT `editorial_mcp_connections_chk_2` CHECK ((length(`session_digest`) = 32)),
  CONSTRAINT `editorial_mcp_connections_chk_3` CHECK ((`content_version` > 0)),
  CONSTRAINT `editorial_mcp_connections_chk_4` CHECK ((`draft_revision` > 0)),
  CONSTRAINT `editorial_mcp_scope` CHECK (((0 <> `share_text`) or (0 <> `share_seo`) or (0 <> `share_media`) or (0 <> `share_artwork`)))
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `editorial_review_comments` (
  `comment_id` binary(16) NOT NULL,
  `site_id` binary(16) NOT NULL,
  `review_id` binary(16) NOT NULL,
  `request_id` binary(16) NOT NULL,
  `author_id` binary(16) NOT NULL,
  `body` text NOT NULL,
  `created_at` datetime(6) NOT NULL,
  PRIMARY KEY (`comment_id`),
  UNIQUE KEY `site_id` (`site_id`,`request_id`),
  KEY `site_id_2` (`site_id`,`author_id`),
  KEY `editorial_review_comment_page` (`site_id`,`review_id`,`comment_id`),
  CONSTRAINT `editorial_review_comments_ibfk_1` FOREIGN KEY (`site_id`, `review_id`) REFERENCES `editorial_reviews` (`site_id`, `review_id`),
  CONSTRAINT `editorial_review_comments_ibfk_2` FOREIGN KEY (`site_id`, `author_id`) REFERENCES `site_users` (`site_id`, `user_id`),
  CONSTRAINT `editorial_review_comments_chk_1` CHECK ((length(`body`) between 1 and 4000))
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `editorial_reviews` (
  `review_id` binary(16) NOT NULL,
  `site_id` binary(16) NOT NULL,
  `content_id` binary(16) NOT NULL,
  `revision` bigint NOT NULL,
  `requester_id` binary(16) NOT NULL,
  `reviewer_id` binary(16) DEFAULT NULL,
  `state` varchar(20) NOT NULL,
  `version` bigint NOT NULL,
  `request_note` text NOT NULL,
  `decision_note` text NOT NULL,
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
  CONSTRAINT `editorial_reviews_chk_1` CHECK ((`revision` > 0)),
  CONSTRAINT `editorial_reviews_chk_2` CHECK ((length(`request_note`) <= 4000)),
  CONSTRAINT `editorial_reviews_chk_3` CHECK ((length(`decision_note`) <= 4000)),
  CONSTRAINT `editorial_reviews_chk_4` CHECK (((`reviewer_id` is null) or (`reviewer_id` <> `requester_id`))),
  CONSTRAINT `editorial_reviews_chk_5` CHECK (((`decided_by` is null) or ((`decided_by` <> `requester_id`) and ((`reviewer_id` is null) or (`decided_by` = `reviewer_id`))))),
  CONSTRAINT `editorial_reviews_chk_6` CHECK ((((`state` = 'pending') and (`version` = 1) and (`decided_by` is null) and (`decided_at` is null) and (`decision_note` = '')) or ((`state` in ('approved','changes_requested')) and (`version` = 2) and (`decided_by` is not null) and (`decided_at` is not null))))
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `editorial_writing_guides` (
  `site_id` binary(16) NOT NULL,
  `locale` varbinary(35) NOT NULL,
  `instructions` text NOT NULL,
  `version` bigint NOT NULL,
  PRIMARY KEY (`site_id`,`locale`),
  CONSTRAINT `editorial_writing_guides_chk_1` CHECK ((length(`instructions`) <= 4096)),
  CONSTRAINT `editorial_writing_guides_chk_2` CHECK ((`version` > 0))
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `federated_attempts` (
  `site_id` binary(16) NOT NULL,
  `attempt_digest` binary(32) NOT NULL,
  `expires_at` datetime(6) NOT NULL,
  PRIMARY KEY (`site_id`,`attempt_digest`),
  KEY `federated_attempt_expiry` (`site_id`,`expires_at`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;

CREATE TABLE `federated_identities` (
  `site_id` binary(16) NOT NULL,
  `user_id` binary(16) NOT NULL,
  `identity_digest` varbinary(32) NOT NULL,
  PRIMARY KEY (`site_id`,`identity_digest`),
  UNIQUE KEY `site_id` (`site_id`,`user_id`),
  CONSTRAINT `federated_identities_ibfk_1` FOREIGN KEY (`site_id`, `user_id`) REFERENCES `site_users` (`site_id`, `user_id`),
  CONSTRAINT `federated_identities_chk_1` CHECK ((length(`identity_digest`) = 32))
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `form_notification_actions` (
  `site_id` binary(16) NOT NULL,
  `action_key` varbinary(63) NOT NULL,
  `version` bigint NOT NULL,
  `sender` varchar(254) CHARACTER SET ascii COLLATE ascii_general_ci NOT NULL,
  `recipient` varchar(254) CHARACTER SET ascii COLLATE ascii_general_ci NOT NULL,
  `subject` text NOT NULL,
  PRIMARY KEY (`site_id`,`action_key`,`version`),
  CONSTRAINT `form_notification_actions_chk_1` CHECK ((`version` > 0))
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `form_submissions` (
  `site_id` binary(16) NOT NULL,
  `form_key` varbinary(63) NOT NULL,
  `submission_id` binary(16) NOT NULL,
  `form_version` bigint NOT NULL,
  `type_id` binary(16) NOT NULL,
  `schema_version` bigint NOT NULL,
  `fields` json NOT NULL,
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
  CONSTRAINT `form_submissions_ibfk_2` FOREIGN KEY (`type_id`, `schema_version`) REFERENCES `schema_versions` (`type_id`, `schema_version`),
  CONSTRAINT `form_submissions_chk_1` CHECK ((`form_version` > 0))
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;

CREATE TABLE `hybrid_type_upgrades` (
  `type_id` binary(16) NOT NULL,
  `last_content_id` binary(16) DEFAULT NULL,
  `last_revision` bigint NOT NULL DEFAULT '0',
  `definitions_done` tinyint(1) NOT NULL DEFAULT '0',
  `original_definition` json DEFAULT NULL,
  `completed_at` datetime(6) DEFAULT NULL,
  PRIMARY KEY (`type_id`),
  CONSTRAINT `hybrid_type_upgrades_ibfk_1` FOREIGN KEY (`type_id`) REFERENCES `content_types` (`type_id`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `image_description_terms` (
  `site_id` binary(16) NOT NULL,
  `version_id` binary(16) NOT NULL,
  `term` varbinary(2048) NOT NULL,
  PRIMARY KEY (`site_id`,`version_id`,`term`),
  KEY `image_description_terms_lookup_idx` (`site_id`,`term`,`version_id`),
  CONSTRAINT `image_description_terms_ibfk_1` FOREIGN KEY (`site_id`, `version_id`) REFERENCES `image_descriptions` (`site_id`, `version_id`) ON DELETE CASCADE,
  CONSTRAINT `image_description_terms_chk_1` CHECK ((length(`term`) > 0))
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `image_descriptions` (
  `site_id` binary(16) NOT NULL,
  `version_id` binary(16) NOT NULL,
  `description` text NOT NULL,
  `revision` bigint NOT NULL,
  PRIMARY KEY (`site_id`,`version_id`),
  CONSTRAINT `image_descriptions_ibfk_1` FOREIGN KEY (`site_id`, `version_id`) REFERENCES `private_file_versions` (`site_id`, `version_id`) ON DELETE CASCADE,
  CONSTRAINT `image_descriptions_chk_1` CHECK ((length(`description`) <= 1024)),
  CONSTRAINT `image_descriptions_chk_2` CHECK ((`revision` > 0))
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `image_job_daily_limits` (
  `site_id` binary(16) NOT NULL,
  `day_utc` char(10) NOT NULL,
  `jobs_created` bigint NOT NULL,
  PRIMARY KEY (`site_id`),
  CONSTRAINT `image_job_daily_limits_chk_1` CHECK ((`jobs_created` between 0 and 1000))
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
  `state` varchar(20) NOT NULL,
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
  CONSTRAINT `image_jobs_chk_1` CHECK ((`state` in ('queued','leased','submitting','running','cancel_requested','completed','failed','cancelled','uncertain'))),
  CONSTRAINT `image_jobs_chk_2` CHECK (((`state` = 'completed') = (`version_id` is not null))),
  CONSTRAINT `image_jobs_chk_3` CHECK (((`lease_owner` is null) = (`lease_token` is null)))
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `import_jobs` (
  `site_id` binary(16) NOT NULL,
  `job_id` binary(16) NOT NULL,
  `kind` varchar(16) NOT NULL,
  `state` varchar(16) NOT NULL,
  `phase` varchar(16) NOT NULL,
  `actor_id` binary(16) NOT NULL,
  `host_id` binary(16) NOT NULL,
  `publish` tinyint(1) NOT NULL,
  `path_templates` tinyint(1) NOT NULL,
  `has_uploads` tinyint(1) NOT NULL,
  `source_name` varchar(255) NOT NULL,
  `items_total` bigint NOT NULL,
  `items_done` bigint NOT NULL,
  `attempts` int NOT NULL,
  `problem` varchar(1024) NOT NULL,
  `report` mediumtext,
  `lease_owner` binary(16) DEFAULT NULL,
  `lease_expires_at` datetime(6) DEFAULT NULL,
  `created_at` datetime(6) NOT NULL,
  `started_at` datetime(6) DEFAULT NULL,
  `updated_at` datetime(6) NOT NULL,
  `finished_at` datetime(6) DEFAULT NULL,
  PRIMARY KEY (`site_id`,`job_id`),
  KEY `import_jobs_recent_idx` (`site_id`,`created_at`),
  CONSTRAINT `import_jobs_chk_1` CHECK ((`kind` = 'wordpress')),
  CONSTRAINT `import_jobs_chk_2` CHECK ((`state` in ('queued','running','stopping','stopped','completed','failed','discarded'))),
  CONSTRAINT `import_jobs_chk_3` CHECK ((`phase` in ('waiting','unpacking','importing'))),
  CONSTRAINT `import_jobs_chk_4` CHECK ((`items_total` >= 0)),
  CONSTRAINT `import_jobs_chk_5` CHECK ((`items_done` >= 0)),
  CONSTRAINT `import_jobs_chk_6` CHECK ((`attempts` >= 0))
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `mail_attempts` (
  `site_id` binary(16) NOT NULL,
  `mail_id` binary(16) NOT NULL,
  `attempt` int NOT NULL,
  `started_at` datetime(6) NOT NULL,
  `finished_at` datetime(6) DEFAULT NULL,
  `outcome` varchar(10) NOT NULL,
  `outcome_code` varchar(32) NOT NULL,
  `connection_key` varchar(32) DEFAULT NULL,
  `provider` varchar(8) CHARACTER SET ascii COLLATE ascii_bin DEFAULT NULL,
  `provider_receipt` varchar(256) CHARACTER SET ascii COLLATE ascii_bin DEFAULT NULL,
  `postmark_generation` bigint DEFAULT NULL,
  `postmark_server_id` bigint DEFAULT NULL,
  `postmark_stream` varchar(80) CHARACTER SET ascii COLLATE ascii_bin DEFAULT NULL,
  `postmark_recipient_digest` char(64) CHARACTER SET ascii COLLATE ascii_bin DEFAULT NULL,
  PRIMARY KEY (`site_id`,`mail_id`,`attempt`),
  KEY `mail_attempt_receipt` (`site_id`,`provider`,`provider_receipt`),
  CONSTRAINT `mail_attempts_ibfk_1` FOREIGN KEY (`site_id`, `mail_id`) REFERENCES `mail_intents` (`site_id`, `mail_id`),
  CONSTRAINT `mail_attempt_receipt_pair` CHECK ((((`provider` is null) and (`provider_receipt` is null)) or ((`provider` is not null) and (`provider` in ('ses','postmark','mailgun','sendgrid')) and (`provider_receipt` is not null) and (`provider_receipt` <> '') and (`outcome` = 'accepted')))),
  CONSTRAINT `mail_attempts_chk_1` CHECK ((`attempt` > 0)),
  CONSTRAINT `postmark_attempt_binding` CHECK ((((`postmark_generation` is null) and (`postmark_server_id` is null) and (`postmark_stream` is null) and (`postmark_recipient_digest` is null)) or ((`postmark_generation` is not null) and (`postmark_generation` > 0) and (`postmark_server_id` is not null) and (`postmark_server_id` > 0) and (`postmark_stream` is not null) and (`postmark_stream` <> _ascii'') and (`postmark_recipient_digest` is not null) and (`postmark_recipient_digest` <> _ascii''))))
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `mail_failure_alerts` (
  `site_id` binary(16) NOT NULL,
  `mail_id` binary(16) NOT NULL,
  `mail_attempt` int NOT NULL,
  `event_id` binary(16) NOT NULL,
  `outcome` varchar(7) NOT NULL,
  `detected_at` datetime(6) NOT NULL,
  `delivery_state` varchar(9) NOT NULL,
  `delivery_attempts` int NOT NULL,
  `available_at` datetime(6) NOT NULL,
  `lease_token` binary(16) DEFAULT NULL,
  PRIMARY KEY (`site_id`,`mail_id`,`mail_attempt`),
  UNIQUE KEY `site_id` (`site_id`,`event_id`),
  KEY `mail_failure_alerts_due` (`site_id`,`delivery_state`,`available_at`,`event_id`),
  CONSTRAINT `mail_failure_alerts_ibfk_1` FOREIGN KEY (`site_id`, `mail_id`) REFERENCES `mail_intents` (`site_id`, `mail_id`),
  CONSTRAINT `mail_failure_alerts_chk_1` CHECK ((`mail_attempt` >= 0)),
  CONSTRAINT `mail_failure_alerts_chk_2` CHECK ((`outcome` in ('failed','unknown'))),
  CONSTRAINT `mail_failure_alerts_chk_3` CHECK ((`delivery_state` in ('ready','leased','delivered'))),
  CONSTRAINT `mail_failure_alerts_chk_4` CHECK ((`delivery_attempts` >= 0)),
  CONSTRAINT `mail_failure_alerts_chk_5` CHECK ((((`delivery_state` = 'leased') and (`lease_token` is not null)) or ((`delivery_state` <> 'leased') and (`lease_token` is null))))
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
  `state` varchar(10) NOT NULL,
  `attempts` int NOT NULL,
  `retry_base` int NOT NULL,
  `lease_token` binary(16) DEFAULT NULL,
  `submission_started` tinyint(1) NOT NULL,
  `outcome_code` varchar(32) NOT NULL,
  `recipient_digest` char(64) CHARACTER SET ascii COLLATE ascii_bin DEFAULT NULL,
  PRIMARY KEY (`site_id`,`mail_id`),
  UNIQUE KEY `site_id` (`site_id`,`key_digest`),
  KEY `mail_intents_ready` (`site_id`,`state`,`available_at`,`mail_id`),
  KEY `mail_intents_state_listing` (`state`,`site_id`,`mail_id`),
  KEY `mail_intents_recipient` (`site_id`,`recipient_digest`,`mail_id`),
  CONSTRAINT `mail_intents_chk_1` CHECK ((`state` in ('queued','leased','accepted','failed','unknown'))),
  CONSTRAINT `mail_intents_chk_2` CHECK ((`attempts` >= 0)),
  CONSTRAINT `mail_intents_chk_3` CHECK (((`retry_base` >= 0) and (`retry_base` <= `attempts`))),
  CONSTRAINT `mail_intents_chk_4` CHECK ((((`state` = 'leased') and (`lease_token` is not null)) or ((`state` <> 'leased') and (`lease_token` is null)))),
  CONSTRAINT `mail_intents_chk_5` CHECK ((`recipient_digest` <> ''))
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `mail_reconciliations` (
  `site_id` binary(16) NOT NULL,
  `mail_id` binary(16) NOT NULL,
  `decision_id` binary(16) NOT NULL,
  `attempt` int NOT NULL,
  `actor_id` binary(16) DEFAULT NULL,
  `resolution` varchar(8) NOT NULL,
  `decided_at` datetime(6) NOT NULL,
  PRIMARY KEY (`site_id`,`mail_id`,`decision_id`),
  CONSTRAINT `mail_reconciliations_ibfk_1` FOREIGN KEY (`site_id`, `mail_id`) REFERENCES `mail_intents` (`site_id`, `mail_id`),
  CONSTRAINT `mail_reconciliations_chk_1` CHECK ((`attempt` >= 0)),
  CONSTRAINT `mail_reconciliations_chk_2` CHECK ((`resolution` in ('accepted','failed','resend')))
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `mail_routes` (
  `site_id` binary(16) NOT NULL,
  `version` bigint NOT NULL,
  `document` mediumtext NOT NULL,
  `updated_at` datetime(6) NOT NULL,
  `updated_by` binary(16) DEFAULT NULL,
  PRIMARY KEY (`site_id`),
  CONSTRAINT `mail_routes_chk_1` CHECK ((`version` > 0)),
  CONSTRAINT `mail_routes_chk_2` CHECK ((length(`document`) between 2 and 262144))
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `mail_templates` (
  `site_id` binary(16) NOT NULL,
  `notification` varchar(64) NOT NULL,
  `locale` varchar(35) NOT NULL,
  `version` bigint NOT NULL,
  `subject` varchar(200) NOT NULL,
  `body` text NOT NULL,
  `updated_at` datetime(6) NOT NULL,
  `updated_by` binary(16) DEFAULT NULL,
  PRIMARY KEY (`site_id`,`notification`,`locale`),
  CONSTRAINT `mail_templates_chk_1` CHECK ((`version` > 0)),
  CONSTRAINT `mail_templates_chk_2` CHECK ((`subject` <> '')),
  CONSTRAINT `mail_templates_chk_3` CHECK (((`body` <> '') and (length(`body`) <= 16384)))
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `mail_worker_reports` (
  `site_id` binary(16) NOT NULL,
  `worker_id` binary(16) NOT NULL,
  `started_at` datetime(6) NOT NULL,
  `reported_at` datetime(6) NOT NULL,
  `transport` text NOT NULL,
  PRIMARY KEY (`site_id`,`worker_id`),
  KEY `mail_worker_reports_recent` (`site_id`,`reported_at`),
  CONSTRAINT `mail_worker_reports_chk_1` CHECK ((length(`transport`) between 2 and 16384))
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `measurement_settings` (
  `site_id` binary(16) NOT NULL,
  `enabled` tinyint(1) NOT NULL,
  `measurement_id` varchar(34) NOT NULL,
  `settings_version` bigint NOT NULL,
  PRIMARY KEY (`site_id`),
  CONSTRAINT `measurement_settings_chk_1` CHECK (((`settings_version` > 0) and (`settings_version` <= 9007199254740991))),
  CONSTRAINT `measurement_settings_chk_2` CHECK (((0 = `enabled`) or (`measurement_id` <> '')))
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `media_rights` (
  `site_id` binary(16) NOT NULL,
  `version_id` binary(16) NOT NULL,
  `territory` varchar(6) CHARACTER SET ascii COLLATE ascii_bin NOT NULL,
  `rights_revision` bigint NOT NULL,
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
  CONSTRAINT `media_rights_chk_1` CHECK ((`rights_revision` > 0)),
  CONSTRAINT `media_rights_chk_2` CHECK (((`valid_from` is null) or (`expires_at` is null) or (`valid_from` < `expires_at`)))
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `media_texts` (
  `site_id` binary(16) NOT NULL,
  `version_id` binary(16) NOT NULL,
  `locale` varchar(35) CHARACTER SET utf8mb4 COLLATE utf8mb4_bin NOT NULL,
  `alt` text NOT NULL,
  `caption` text NOT NULL,
  `revision` bigint NOT NULL,
  PRIMARY KEY (`site_id`,`version_id`,`locale`),
  CONSTRAINT `media_texts_ibfk_1` FOREIGN KEY (`site_id`, `version_id`) REFERENCES `private_file_versions` (`site_id`, `version_id`) ON DELETE CASCADE,
  CONSTRAINT `media_texts_chk_1` CHECK ((length(`alt`) <= 2048)),
  CONSTRAINT `media_texts_chk_2` CHECK ((length(`caption`) <= 8192)),
  CONSTRAINT `media_texts_chk_3` CHECK ((`revision` > 0))
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `module_projections` (
  `site_id` binary(16) NOT NULL,
  `consumer` varchar(64) CHARACTER SET utf8mb4 COLLATE utf8mb4_bin NOT NULL,
  `content_id` binary(16) NOT NULL,
  `projection_version` bigint NOT NULL,
  `publication_generation` bigint NOT NULL,
  `revision` bigint NOT NULL,
  `projection_data` mediumtext NOT NULL,
  PRIMARY KEY (`site_id`,`consumer`,`content_id`,`projection_version`),
  KEY `content_id` (`content_id`,`site_id`),
  CONSTRAINT `module_projections_ibfk_1` FOREIGN KEY (`content_id`, `site_id`) REFERENCES `content_items` (`content_id`, `site_id`),
  CONSTRAINT `module_projections_chk_1` CHECK ((`projection_version` > 0)),
  CONSTRAINT `module_projections_chk_2` CHECK ((`publication_generation` > 0)),
  CONSTRAINT `module_projections_chk_3` CHECK ((`revision` >= 0))
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `module_states` (
  `package_version` varchar(29) CHARACTER SET ascii COLLATE ascii_bin NOT NULL DEFAULT '',
  `package_digest` varchar(64) CHARACTER SET ascii COLLATE ascii_bin NOT NULL DEFAULT '',
  `dependencies` text,
  `module_id` varchar(48) CHARACTER SET ascii COLLATE ascii_bin NOT NULL,
  `enabled` tinyint(1) NOT NULL,
  `generation` bigint NOT NULL DEFAULT '1',
  PRIMARY KEY (`module_id`),
  CONSTRAINT `module_states_chk_1` CHECK ((`enabled` in (0,1))),
  CONSTRAINT `module_states_chk_2` CHECK ((`generation` > 0)),
  CONSTRAINT `module_states_chk_3` CHECK ((((`package_version` = '') and (`package_digest` = '')) or ((`package_version` <> '') and (char_length(`package_digest`) = 64)))),
  CONSTRAINT `module_states_chk_4` CHECK (((`module_id` <> 'core.content') or (0 <> `enabled`)))
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;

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
  `version` bigint NOT NULL,
  `actor_id` binary(16) NOT NULL,
  `definition` json NOT NULL,
  `created_at` datetime(6) NOT NULL,
  PRIMARY KEY (`site_id`,`locale`,`menu_key`,`version`),
  CONSTRAINT `navigation_menu_audit_chk_1` CHECK ((`version` > 0))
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
  `version` bigint NOT NULL,
  `definition` json NOT NULL,
  `name` varchar(160) NOT NULL DEFAULT '',
  PRIMARY KEY (`site_id`,`locale`,`menu_key`),
  CONSTRAINT `navigation_menus_chk_1` CHECK ((`version` > 0))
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
  `completed` tinyint(1) NOT NULL DEFAULT '0',
  `destination_fingerprint` varbinary(32) DEFAULT NULL,
  PRIMARY KEY (`primary_site_id`,`provision_key`),
  UNIQUE KEY `primary_site_id` (`primary_site_id`,`site_id`),
  UNIQUE KEY `primary_site_id_2` (`primary_site_id`,`destination_fingerprint`),
  CONSTRAINT `network_provisions_ibfk_1` FOREIGN KEY (`primary_site_id`, `site_id`) REFERENCES `network_sites` (`primary_site_id`, `site_id`),
  CONSTRAINT `network_provisions_chk_1` CHECK (((`destination_fingerprint` is null) or (length(`destination_fingerprint`) = 32))),
  CONSTRAINT `network_provisions_chk_2` CHECK (((0 = `completed`) or (`destination_fingerprint` is not null)))
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `network_site_origins` (
  `origin` varchar(267) CHARACTER SET ascii COLLATE ascii_bin NOT NULL,
  `primary_site_id` binary(16) NOT NULL,
  `site_id` binary(16) NOT NULL,
  `origin_role` varchar(8) NOT NULL,
  PRIMARY KEY (`origin`),
  UNIQUE KEY `primary_site_id` (`primary_site_id`,`site_id`,`origin_role`),
  CONSTRAINT `network_site_origins_ibfk_1` FOREIGN KEY (`primary_site_id`, `site_id`) REFERENCES `network_sites` (`primary_site_id`, `site_id`),
  CONSTRAINT `network_site_origins_chk_1` CHECK ((((`origin_role` = 'public') and (length(`origin_role`) = 6)) or ((`origin_role` = 'desk') and (length(`origin_role`) = 4))))
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `network_sites` (
  `primary_site_id` binary(16) NOT NULL,
  `site_id` binary(16) NOT NULL,
  `host_id` binary(16) NOT NULL,
  `display_name` varchar(120) NOT NULL,
  `version` bigint NOT NULL,
  PRIMARY KEY (`primary_site_id`,`site_id`),
  UNIQUE KEY `primary_site_id` (`primary_site_id`,`host_id`),
  CONSTRAINT `network_sites_ibfk_1` FOREIGN KEY (`primary_site_id`) REFERENCES `network_directory` (`primary_site_id`),
  CONSTRAINT `network_sites_chk_1` CHECK ((`version` > 0))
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
  `utc_day` int NOT NULL,
  PRIMARY KEY (`site_id`,`utc_day`,`host_id`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `not_found_hits` (
  `site_id` binary(16) NOT NULL,
  `host_id` binary(16) NOT NULL,
  `utc_day` int NOT NULL,
  `normalized_path` varbinary(512) NOT NULL,
  `hits` bigint NOT NULL,
  `last_seen` datetime(6) NOT NULL,
  PRIMARY KEY (`site_id`,`host_id`,`utc_day`,`normalized_path`),
  KEY `site_id` (`site_id`,`utc_day`,`host_id`),
  CONSTRAINT `not_found_hits_ibfk_1` FOREIGN KEY (`site_id`, `utc_day`, `host_id`) REFERENCES `not_found_days` (`site_id`, `utc_day`, `host_id`) ON DELETE CASCADE
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `outbox` (
  `event_id` binary(16) NOT NULL,
  `event_name` varchar(128) NOT NULL,
  `event_version` bigint NOT NULL,
  `site_id` binary(16) NOT NULL,
  `content_id` binary(16) NOT NULL,
  `revision` bigint NOT NULL,
  `publication_generation` bigint NOT NULL,
  `payload` json NOT NULL,
  `created_at` datetime(6) NOT NULL,
  PRIMARY KEY (`event_id`),
  UNIQUE KEY `outbox_site_event` (`site_id`,`event_id`),
  KEY `outbox_publication_lookup` (`content_id`,`site_id`,`publication_generation`),
  CONSTRAINT `outbox_ibfk_1` FOREIGN KEY (`content_id`, `site_id`) REFERENCES `content_items` (`content_id`, `site_id`),
  CONSTRAINT `outbox_chk_1` CHECK ((`event_version` > 0)),
  CONSTRAINT `outbox_chk_2` CHECK ((`revision` > 0)),
  CONSTRAINT `outbox_chk_3` CHECK ((`publication_generation` > 0))
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `outbox_deliveries` (
  `site_id` binary(16) NOT NULL,
  `event_id` binary(16) NOT NULL,
  `consumer` varbinary(64) NOT NULL,
  `state` varchar(9) NOT NULL,
  `attempts` int NOT NULL,
  `available_at` datetime(6) NOT NULL,
  `lease_owner` binary(16) DEFAULT NULL,
  `lease_token` binary(16) DEFAULT NULL,
  `failure_reason` varchar(32) NOT NULL,
  PRIMARY KEY (`site_id`,`consumer`,`event_id`),
  KEY `site_id` (`site_id`,`event_id`),
  KEY `outbox_deliveries_ready` (`site_id`,`consumer`,`state`,`available_at`,`event_id`),
  KEY `outbox_deliveries_event_listing` (`event_id`,`site_id`,`consumer`),
  CONSTRAINT `outbox_deliveries_ibfk_1` FOREIGN KEY (`site_id`, `event_id`) REFERENCES `outbox` (`site_id`, `event_id`),
  CONSTRAINT `outbox_deliveries_chk_1` CHECK ((`state` in ('ready','leased','completed','failed'))),
  CONSTRAINT `outbox_deliveries_chk_2` CHECK ((`attempts` >= 0)),
  CONSTRAINT `outbox_deliveries_chk_3` CHECK ((((`state` = 'leased') and (`lease_owner` is not null) and (`lease_token` is not null)) or ((`state` <> 'leased') and (`lease_owner` is null) and (`lease_token` is null))))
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
  `status` int NOT NULL,
  `version` bigint NOT NULL,
  `active` tinyint(1) NOT NULL,
  PRIMARY KEY (`site_id`,`host_id`,`source_prefix`),
  CONSTRAINT `pattern_redirects_chk_1` CHECK ((`status` in (301,302,307,308))),
  CONSTRAINT `pattern_redirects_chk_2` CHECK ((`version` > 0)),
  CONSTRAINT `pattern_redirects_chk_3` CHECK ((`active` in (0,1)))
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `postmark_event_sources` (
  `site_id` binary(16) NOT NULL,
  `generation` bigint NOT NULL,
  `enabled` tinyint(1) NOT NULL,
  `server_id` bigint NOT NULL,
  `stream` varchar(80) CHARACTER SET ascii COLLATE ascii_bin NOT NULL,
  `recipient_key_fingerprint` char(64) CHARACTER SET ascii COLLATE ascii_bin NOT NULL,
  `auth_fingerprint` char(64) CHARACTER SET ascii COLLATE ascii_bin NOT NULL,
  `updated_at` datetime(6) NOT NULL,
  PRIMARY KEY (`site_id`),
  CONSTRAINT `postmark_event_sources_chk_1` CHECK ((`generation` > 0)),
  CONSTRAINT `postmark_event_sources_chk_2` CHECK ((`server_id` > 0))
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `postmark_event_traces` (
  `site_id` binary(16) NOT NULL,
  `generation` bigint NOT NULL,
  `trace_digest` char(64) CHARACTER SET ascii COLLATE ascii_bin NOT NULL,
  `event_id` binary(16) NOT NULL,
  PRIMARY KEY (`site_id`,`generation`,`trace_digest`),
  KEY `site_id` (`site_id`,`event_id`),
  CONSTRAINT `postmark_event_traces_ibfk_1` FOREIGN KEY (`site_id`, `event_id`) REFERENCES `postmark_events` (`site_id`, `event_id`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `postmark_events` (
  `site_id` binary(16) NOT NULL,
  `event_id` binary(16) NOT NULL,
  `generation` bigint NOT NULL,
  `semantic_key` char(64) CHARACTER SET ascii COLLATE ascii_bin NOT NULL,
  `kind` varchar(16) CHARACTER SET ascii COLLATE ascii_bin NOT NULL,
  `provider_receipt` varchar(36) CHARACTER SET ascii COLLATE ascii_bin NOT NULL,
  `recipient_digest` char(64) CHARACTER SET ascii COLLATE ascii_bin NOT NULL,
  `bounce_type` int DEFAULT NULL,
  `occurred_at` datetime(6) NOT NULL,
  `received_at` datetime(6) NOT NULL,
  `next_attempt_at` datetime(6) NOT NULL,
  `expires_at` datetime(6) NOT NULL,
  `state` varchar(16) CHARACTER SET ascii COLLATE ascii_bin NOT NULL,
  `mail_id` binary(16) DEFAULT NULL,
  `attempt` int DEFAULT NULL,
  PRIMARY KEY (`site_id`,`event_id`),
  UNIQUE KEY `site_id` (`site_id`,`generation`,`semantic_key`),
  KEY `postmark_events_pending` (`site_id`,`generation`,`state`,`next_attempt_at`,`event_id`),
  KEY `postmark_events_expiry` (`site_id`,`expires_at`,`event_id`),
  CONSTRAINT `postmark_events_chk_1` CHECK ((`generation` > 0)),
  CONSTRAINT `postmark_events_chk_2` CHECK ((`kind` in (_ascii'delivery',_ascii'bounce',_ascii'complaint'))),
  CONSTRAINT `postmark_events_chk_3` CHECK ((`state` in (_ascii'pending',_ascii'matched',_ascii'unmatched',_ascii'ambiguous'))),
  CONSTRAINT `postmark_events_chk_4` CHECK ((((`mail_id` is null) and (`attempt` is null)) or ((`mail_id` is not null) and (`attempt` is not null) and (`attempt` > 0))))
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `pressprout_restore_state` (
  `singleton` int NOT NULL,
  `site_id` varchar(36) NOT NULL,
  `cache_epoch` varchar(36) NOT NULL,
  `runtime_digest` char(64) NOT NULL,
  `phase` varchar(10) NOT NULL,
  PRIMARY KEY (`singleton`),
  CONSTRAINT `pressprout_restore_state_chk_1` CHECK ((`singleton` = 1)),
  CONSTRAINT `pressprout_restore_state_chk_2` CHECK ((`phase` in ('restoring','verified','ready')))
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;

CREATE TABLE `preview_grants` (
  `site_id` binary(16) NOT NULL,
  `session_digest` binary(32) NOT NULL,
  `token_digest` binary(32) NOT NULL,
  `preview_id` binary(16) NOT NULL,
  `content_id` binary(16) NOT NULL,
  `revision` bigint NOT NULL,
  `locale` varchar(64) CHARACTER SET utf8mb4 COLLATE utf8mb4_bin NOT NULL,
  `theme_generation` bigint NOT NULL,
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
  CONSTRAINT `preview_grants_ibfk_2` FOREIGN KEY (`content_id`, `revision`) REFERENCES `article_revisions` (`content_id`, `revision`) ON DELETE CASCADE,
  CONSTRAINT `preview_grants_chk_1` CHECK ((`revision` > 0)),
  CONSTRAINT `preview_grants_chk_2` CHECK ((`theme_generation` >= 0))
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `private_blob_releases` (
  `checksum` char(64) NOT NULL,
  `released_at` datetime(6) NOT NULL,
  PRIMARY KEY (`checksum`),
  KEY `private_blob_releases_time_idx` (`released_at`,`checksum`),
  CONSTRAINT `private_blob_releases_chk_1` CHECK (regexp_like(`checksum`,'^[0-9a-f]{64}$'))
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `private_file_versions` (
  `site_id` binary(16) NOT NULL,
  `version_id` binary(16) NOT NULL,
  `file_id` binary(16) NOT NULL,
  `checksum` char(64) NOT NULL,
  `byte_length` bigint NOT NULL,
  `detected_type` varchar(128) NOT NULL,
  `display_name` varchar(255) NOT NULL,
  `created_at` datetime(6) NOT NULL,
  `editorial` tinyint(1) NOT NULL DEFAULT '0',
  PRIMARY KEY (`site_id`,`version_id`),
  KEY `editorial_media_idx` (`site_id`,`editorial`,`version_id`),
  KEY `media_name_idx` (`site_id`,`display_name`,`version_id`),
  KEY `editorial_media_name_idx` (`site_id`,`editorial`,`display_name`,`version_id`),
  CONSTRAINT `private_file_versions_chk_1` CHECK ((`byte_length` > 0))
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `public_featured_media` (
  `site_id` binary(16) NOT NULL,
  `version_id` binary(16) NOT NULL,
  `checksum` char(64) NOT NULL,
  `byte_length` bigint NOT NULL,
  `width` int NOT NULL,
  `height` int NOT NULL,
  PRIMARY KEY (`site_id`,`version_id`),
  CONSTRAINT `public_featured_media_ibfk_1` FOREIGN KEY (`site_id`, `version_id`) REFERENCES `private_file_versions` (`site_id`, `version_id`),
  CONSTRAINT `public_featured_media_chk_1` CHECK ((`byte_length` > 0)),
  CONSTRAINT `public_featured_media_chk_2` CHECK ((`width` > 0)),
  CONSTRAINT `public_featured_media_chk_3` CHECK ((`height` > 0))
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `public_forms` (
  `site_id` binary(16) NOT NULL,
  `form_key` varbinary(63) NOT NULL,
  `version` bigint NOT NULL,
  `type_id` binary(16) NOT NULL,
  `schema_version` bigint NOT NULL,
  `definition` json NOT NULL,
  `window_minute` bigint NOT NULL,
  `window_count` int NOT NULL,
  PRIMARY KEY (`site_id`,`form_key`),
  KEY `type_id` (`type_id`,`site_id`),
  KEY `type_id_2` (`type_id`,`schema_version`),
  CONSTRAINT `public_forms_ibfk_1` FOREIGN KEY (`type_id`, `site_id`) REFERENCES `content_types` (`type_id`, `site_id`),
  CONSTRAINT `public_forms_ibfk_2` FOREIGN KEY (`type_id`, `schema_version`) REFERENCES `schema_versions` (`type_id`, `schema_version`),
  CONSTRAINT `public_forms_chk_1` CHECK ((`version` > 0)),
  CONSTRAINT `public_forms_chk_2` CHECK ((`window_count` >= 0))
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;

CREATE TABLE `public_inline_media` (
  `site_id` binary(16) NOT NULL,
  `version_id` binary(16) NOT NULL,
  `checksum` char(64) NOT NULL,
  `byte_length` bigint NOT NULL,
  `width` int NOT NULL,
  `height` int NOT NULL,
  PRIMARY KEY (`site_id`,`version_id`),
  CONSTRAINT `public_inline_media_ibfk_1` FOREIGN KEY (`site_id`, `version_id`) REFERENCES `private_file_versions` (`site_id`, `version_id`),
  CONSTRAINT `public_inline_media_chk_1` CHECK ((`byte_length` > 0)),
  CONSTRAINT `public_inline_media_chk_2` CHECK ((`width` > 0)),
  CONSTRAINT `public_inline_media_chk_3` CHECK ((`height` > 0))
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
  `revision` bigint NOT NULL,
  `normalized_path` varbinary(512) NOT NULL,
  `visibility` varchar(8) NOT NULL,
  `due_at` datetime(6) NOT NULL,
  `display_timezone` varchar(64) NOT NULL,
  `generation` bigint NOT NULL,
  `state` varchar(10) NOT NULL,
  `failure_reason` varchar(32) NOT NULL,
  `publication_generation` bigint NOT NULL,
  `action` varchar(8) NOT NULL DEFAULT 'publish',
  `expected_public_revision` bigint NOT NULL DEFAULT '0',
  `expected_publication_generation` bigint NOT NULL DEFAULT '0',
  `end_at` datetime(6) DEFAULT NULL,
  `window_started_at` datetime(6) DEFAULT NULL,
  `withdrawal_event_id` binary(16) DEFAULT NULL,
  `campaign_launch` tinyint(1) NOT NULL DEFAULT '0',
  PRIMARY KEY (`schedule_id`),
  UNIQUE KEY `site_id` (`site_id`,`content_id`),
  KEY `content_id` (`content_id`,`site_id`),
  KEY `publication_schedules_due` (`site_id`,`state`,`due_at`,`schedule_id`),
  KEY `publication_schedules_actor_withdrawal` (`site_id`,`actor_id`,`state`,`action`),
  CONSTRAINT `publication_schedules_ibfk_1` FOREIGN KEY (`content_id`, `site_id`) REFERENCES `content_items` (`content_id`, `site_id`),
  CONSTRAINT `publication_schedules_ibfk_2` FOREIGN KEY (`site_id`, `actor_id`) REFERENCES `site_users` (`site_id`, `user_id`),
  CONSTRAINT `publication_schedules_chk_1` CHECK ((`revision` > 0)),
  CONSTRAINT `publication_schedules_chk_2` CHECK ((`visibility` in ('public','private'))),
  CONSTRAINT `publication_schedules_chk_3` CHECK ((`generation` > 0)),
  CONSTRAINT `publication_schedules_chk_4` CHECK ((`state` in ('pending','completed','canceled','failed'))),
  CONSTRAINT `publication_schedules_chk_5` CHECK ((`publication_generation` >= 0))
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `published_field_values` (
  `content_id` binary(16) NOT NULL,
  `type_id` binary(16) NOT NULL,
  `revision` bigint NOT NULL,
  `publication_generation` bigint NOT NULL,
  `value_id` binary(16) NOT NULL,
  `field_id` binary(16) NOT NULL,
  `parent_value_id` binary(16) DEFAULT NULL,
  `row_id` binary(16) DEFAULT NULL,
  `ordinal` bigint NOT NULL,
  `state` varchar(16) NOT NULL,
  `kind` varchar(32) NOT NULL,
  `layout` varchar(64) DEFAULT NULL,
  `text_value` longtext,
  `integer_value` bigint DEFAULT NULL,
  `decimal_value` decimal(38,12) DEFAULT NULL,
  `boolean_value` tinyint(1) DEFAULT NULL,
  `date_value` date DEFAULT NULL,
  `instant_value` datetime(6) DEFAULT NULL,
  `reference_value` binary(16) DEFAULT NULL,
  `json_value` longtext,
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
  CONSTRAINT `published_field_values_bool_check` CHECK (((`boolean_value` is null) or (`boolean_value` = 0) or (`boolean_value` = 1))),
  CONSTRAINT `published_field_values_chk_1` CHECK ((`ordinal` >= 0)),
  CONSTRAINT `published_field_values_hash_check` CHECK ((((`kind` = 'text') and (`state` = 'scalar') and (`text_hash` is not null)) or (((`kind` <> 'text') or (`state` <> 'scalar')) and (`text_hash` is null)))),
  CONSTRAINT `published_field_values_shape_check` CHECK ((((`state` = 'null') and (`row_id` is null) and (`layout` is null) and (`currency` is null) and (`text_value` is null) and (`integer_value` is null) and (`decimal_value` is null) and (`boolean_value` is null) and (`date_value` is null) and (`instant_value` is null) and (`reference_value` is null) and (`json_value` is null)) or ((`state` = 'container') and (`row_id` is not null) and (`layout` is not null) and (`currency` is null) and (`text_value` is null) and (`integer_value` is null) and (`decimal_value` is null) and (`boolean_value` is null) and (`date_value` is null) and (`instant_value` is null) and (`reference_value` is null) and (`json_value` is null)) or ((`state` = 'scalar') and (`row_id` is null) and (`layout` is null) and (((((((((case when (`text_value` is null) then 0 else 1 end) + (case when (`integer_value` is null) then 0 else 1 end)) + (case when (`decimal_value` is null) then 0 else 1 end)) + (case when (`boolean_value` is null) then 0 else 1 end)) + (case when (`date_value` is null) then 0 else 1 end)) + (case when (`instant_value` is null) then 0 else 1 end)) + (case when (`reference_value` is null) then 0 else 1 end)) + (case when (`json_value` is null) then 0 else 1 end)) = 1) and (((`kind` = 'text') and (`text_value` is not null)) or ((`kind` = 'integer') and (`integer_value` is not null)) or (((`kind` = 'decimal') or (`kind` = 'price')) and (`decimal_value` is not null)) or ((`kind` = 'boolean') and (`boolean_value` is not null)) or ((`kind` = 'date') and (`date_value` is not null)) or ((`kind` = 'instant') and (`instant_value` is not null)) or ((`kind` = 'reference') and (`reference_value` is not null)) or ((`kind` = 'json') and (`json_value` is not null))) and (((`kind` = 'price') and (`currency` is not null)) or ((`kind` <> 'price') and (`currency` is null))))))
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `published_items` (
  `content_id` binary(16) NOT NULL,
  `site_id` binary(16) NOT NULL,
  `type_id` binary(16) NOT NULL,
  `locale` varbinary(35) NOT NULL,
  `revision` bigint NOT NULL,
  `title` varchar(1024) NOT NULL,
  `host_id` binary(16) NOT NULL,
  `canonical_path` varbinary(512) NOT NULL,
  `visibility` varchar(16) NOT NULL,
  `published_at` datetime(6) NOT NULL,
  `publication_generation` bigint NOT NULL,
  `noindex` tinyint(1) NOT NULL DEFAULT '0',
  `updated_at` datetime(6) DEFAULT NULL,
  `noimageindex` tinyint(1) DEFAULT NULL,
  `wordpress_feed_member` tinyint(1) NOT NULL DEFAULT '1',
  `excerpt` text,
  `sticky` tinyint(1) NOT NULL DEFAULT '0',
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
  CONSTRAINT `published_items_ibfk_1` FOREIGN KEY (`content_id`, `site_id`, `type_id`, `locale`) REFERENCES `content_items` (`content_id`, `site_id`, `type_id`, `locale`),
  CONSTRAINT `published_items_chk_1` CHECK ((`revision` > 0)),
  CONSTRAINT `published_items_chk_2` CHECK ((`visibility` in ('public','private'))),
  CONSTRAINT `published_items_chk_3` CHECK ((`publication_generation` > 0)),
  CONSTRAINT `published_items_chk_4` CHECK ((`wordpress_feed_member` in (0,1)))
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
  `version` bigint NOT NULL,
  `default_locale` varchar(35) NOT NULL,
  `locales` json NOT NULL,
  `posts_per_page` int NOT NULL DEFAULT '20',
  `feed_items` int NOT NULL DEFAULT '20',
  `feed_content` varchar(7) NOT NULL DEFAULT 'links',
  PRIMARY KEY (`site_id`,`host_id`),
  CONSTRAINT `reading_settings_chk_1` CHECK ((`version` > 0)),
  CONSTRAINT `reading_settings_chk_2` CHECK (((json_type(`locales`) = 'ARRAY') and (json_length(`locales`) between 1 and 32))),
  CONSTRAINT `reading_settings_chk_3` CHECK ((`posts_per_page` between 1 and 100)),
  CONSTRAINT `reading_settings_chk_4` CHECK ((`feed_items` between 1 and 100)),
  CONSTRAINT `reading_settings_chk_5` CHECK (((`feed_content` in ('links','excerpt','full')) and (length(`feed_content`) = length(trim(`feed_content`)))))
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `reading_site_profiles` (
  `site_id` binary(16) NOT NULL,
  `host_id` binary(16) NOT NULL,
  `locale` varchar(35) NOT NULL,
  `site_title` varchar(120) NOT NULL,
  `tagline` varchar(280) NOT NULL,
  PRIMARY KEY (`site_id`,`host_id`,`locale`),
  CONSTRAINT `reading_site_profiles_ibfk_1` FOREIGN KEY (`site_id`, `host_id`) REFERENCES `reading_settings` (`site_id`, `host_id`) ON DELETE CASCADE,
  CONSTRAINT `reading_site_profiles_chk_1` CHECK (((length(`site_title`) > 0) or (length(`tagline`) > 0)))
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `reference_usage_rebuilds` (
  `site_id` binary(16) NOT NULL,
  `after_content_id` binary(16) DEFAULT NULL,
  `after_revision` bigint NOT NULL DEFAULT '0',
  PRIMARY KEY (`site_id`),
  CONSTRAINT `reference_usage_rebuilds_chk_1` CHECK ((`after_revision` >= 0))
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `remote_mcp_admission` (
  `site_id` binary(16) NOT NULL,
  `generation` bigint NOT NULL,
  `enabled` tinyint(1) NOT NULL,
  `config_digest` binary(32) DEFAULT NULL,
  PRIMARY KEY (`site_id`),
  CONSTRAINT `remote_mcp_admission_chk_1` CHECK ((`generation` >= 0)),
  CONSTRAINT `remote_mcp_admission_chk_2` CHECK ((((0 <> `enabled`) and (`config_digest` is not null)) or ((0 = `enabled`) and (`config_digest` is null))))
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `remote_mcp_grants` (
  `site_id` binary(16) NOT NULL,
  `config_digest` binary(32) NOT NULL,
  `config_generation` bigint NOT NULL,
  `grant_id` binary(16) NOT NULL,
  `actor_id` binary(16) NOT NULL,
  `session_digest` binary(32) NOT NULL,
  `client_id` varchar(128) NOT NULL,
  `redirect_uri` varchar(1024) NOT NULL,
  `resource_uri` varchar(1024) NOT NULL,
  `challenge` char(43) NOT NULL,
  `content_id` binary(16) NOT NULL,
  `content_version` bigint NOT NULL,
  `draft_revision` bigint NOT NULL,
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
  `grant_format` smallint NOT NULL DEFAULT '1',
  `full_read` tinyint(1) NOT NULL DEFAULT '0',
  `save_draft` tinyint(1) NOT NULL DEFAULT '0',
  `read_history` tinyint(1) NOT NULL DEFAULT '0',
  PRIMARY KEY (`site_id`,`grant_id`),
  UNIQUE KEY `remote_mcp_code_digest` (`site_id`,`code_digest`),
  UNIQUE KEY `remote_mcp_token_digest` (`site_id`,`token_digest`),
  KEY `remote_mcp_grant_expiry` (`site_id`,`expires_at`,`grant_id`),
  KEY `remote_mcp_actor` (`site_id`,`actor_id`,`grant_id`),
  CONSTRAINT `remote_mcp_grants_chk_1` CHECK ((`config_generation` > 0)),
  CONSTRAINT `remote_mcp_grants_chk_2` CHECK ((`content_version` > 0)),
  CONSTRAINT `remote_mcp_grants_chk_3` CHECK ((`draft_revision` > 0)),
  CONSTRAINT `remote_mcp_grants_chk_5` CHECK (((`code_expires_at` > `approved_at`) and (`expires_at` >= `code_expires_at`))),
  CONSTRAINT `remote_mcp_grants_chk_6` CHECK ((((0 <> `code_consumed`) and (`token_digest` is not null)) or ((0 = `code_consumed`) and (`token_digest` is null)))),
  CONSTRAINT `remote_mcp_history_scopes` CHECK ((((`grant_format` = 1) and (0 = `full_read`) and (0 = `save_draft`) and (0 = `read_history`) and ((0 <> `share_text`) or (0 <> `share_seo`) or (0 <> `share_media`))) or ((`grant_format` = 2) and (0 <> `full_read`) and (0 = `read_history`)) or ((`grant_format` = 3) and (0 <> `full_read`) and (0 <> `read_history`))))
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `remote_mcp_pending` (
  `site_id` binary(16) NOT NULL,
  `config_digest` binary(32) NOT NULL,
  `config_generation` bigint NOT NULL,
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
  CONSTRAINT `remote_mcp_pending_chk_1` CHECK ((`config_generation` > 0)),
  CONSTRAINT `remote_mcp_pending_chk_2` CHECK ((`expires_at` > `created_at`))
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `remote_mcp_pending_operations` (
  `site_id` binary(16) NOT NULL,
  `pending_id` binary(16) NOT NULL,
  `operation_id` varbinary(128) NOT NULL,
  `semantic_version` int NOT NULL,
  PRIMARY KEY (`site_id`,`pending_id`,`operation_id`),
  CONSTRAINT `remote_mcp_pending_operations_ibfk_1` FOREIGN KEY (`site_id`, `pending_id`) REFERENCES `remote_mcp_pending` (`site_id`, `pending_id`) ON DELETE CASCADE,
  CONSTRAINT `remote_mcp_pending_operations_chk_1` CHECK ((length(`operation_id`) between 1 and 128)),
  CONSTRAINT `remote_mcp_pending_operations_chk_2` CHECK ((`semantic_version` between 1 and 2147483647))
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `remote_mcp_site_grant_operations` (
  `site_id` binary(16) NOT NULL,
  `grant_id` binary(16) NOT NULL,
  `operation_id` varbinary(128) NOT NULL,
  `semantic_version` int NOT NULL,
  PRIMARY KEY (`site_id`,`grant_id`,`operation_id`),
  CONSTRAINT `remote_mcp_site_grant_operations_ibfk_1` FOREIGN KEY (`site_id`, `grant_id`) REFERENCES `remote_mcp_site_grants` (`site_id`, `grant_id`) ON DELETE CASCADE,
  CONSTRAINT `remote_mcp_site_grant_operations_chk_1` CHECK ((length(`operation_id`) between 1 and 128)),
  CONSTRAINT `remote_mcp_site_grant_operations_chk_2` CHECK ((`semantic_version` between 1 and 2147483647))
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `remote_mcp_site_grants` (
  `site_id` binary(16) NOT NULL,
  `grant_id` binary(16) NOT NULL,
  `grant_format` smallint NOT NULL DEFAULT '4',
  `config_digest` binary(32) NOT NULL,
  `config_generation` bigint NOT NULL,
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
  CONSTRAINT `remote_mcp_site_grants_chk_1` CHECK ((`grant_format` = 4)),
  CONSTRAINT `remote_mcp_site_grants_chk_2` CHECK ((`config_generation` > 0)),
  CONSTRAINT `remote_mcp_site_grants_chk_3` CHECK (((`code_expires_at` > `approved_at`) and (`expires_at` >= `code_expires_at`))),
  CONSTRAINT `remote_mcp_site_grants_chk_4` CHECK ((((0 <> `code_consumed`) and (`token_digest` is not null)) or ((0 = `code_consumed`) and (`token_digest` is null))))
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `revision_gallery_images` (
  `content_id` binary(16) NOT NULL,
  `revision` bigint NOT NULL,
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
  `revision` bigint NOT NULL,
  `site_id` binary(16) NOT NULL,
  `version_id` binary(16) NOT NULL,
  `direct_reference` tinyint(1) NOT NULL DEFAULT '1',
  PRIMARY KEY (`content_id`,`revision`,`version_id`),
  KEY `revision_inline_images_version_idx` (`site_id`,`version_id`),
  CONSTRAINT `revision_inline_images_ibfk_1` FOREIGN KEY (`content_id`, `revision`) REFERENCES `article_revisions` (`content_id`, `revision`) ON DELETE CASCADE,
  CONSTRAINT `revision_inline_images_ibfk_2` FOREIGN KEY (`site_id`, `version_id`) REFERENCES `private_file_versions` (`site_id`, `version_id`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `revision_reference_uses` (
  `site_id` binary(16) NOT NULL,
  `target_kind` varchar(8) NOT NULL,
  `target_id` binary(16) NOT NULL,
  `content_id` binary(16) NOT NULL,
  `revision` bigint NOT NULL,
  `ordinal` int NOT NULL,
  `occurrence_path` varchar(1450) NOT NULL,
  `field_key` varchar(128) NOT NULL,
  `target_revision` bigint NOT NULL DEFAULT '0',
  PRIMARY KEY (`site_id`,`target_kind`,`target_id`,`content_id`,`revision`,`ordinal`),
  UNIQUE KEY `site_id` (`site_id`,`content_id`,`revision`,`ordinal`),
  CONSTRAINT `revision_reference_uses_ibfk_1` FOREIGN KEY (`site_id`, `content_id`, `revision`) REFERENCES `revision_usage_sets` (`site_id`, `content_id`, `revision`) ON DELETE CASCADE,
  CONSTRAINT `revision_reference_uses_chk_1` CHECK ((`target_kind` in ('article','media'))),
  CONSTRAINT `revision_reference_uses_chk_2` CHECK ((`ordinal` >= 0)),
  CONSTRAINT `revision_reference_uses_chk_3` CHECK ((`target_revision` >= 0))
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `revision_shared_editions` (
  `content_id` binary(16) NOT NULL,
  `revision` bigint NOT NULL,
  `edition_id` binary(16) NOT NULL,
  PRIMARY KEY (`content_id`,`revision`),
  KEY `edition_id` (`edition_id`),
  CONSTRAINT `revision_shared_editions_ibfk_1` FOREIGN KEY (`content_id`, `revision`) REFERENCES `article_revisions` (`content_id`, `revision`),
  CONSTRAINT `revision_shared_editions_ibfk_2` FOREIGN KEY (`edition_id`) REFERENCES `shared_field_editions` (`edition_id`),
  CONSTRAINT `revision_shared_editions_chk_1` CHECK ((`revision` > 0))
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `revision_usage_sets` (
  `site_id` binary(16) NOT NULL,
  `content_id` binary(16) NOT NULL,
  `revision` bigint NOT NULL,
  `occurrence_count` int NOT NULL,
  PRIMARY KEY (`site_id`,`content_id`,`revision`),
  KEY `content_id` (`content_id`,`site_id`),
  KEY `content_id_2` (`content_id`,`revision`),
  CONSTRAINT `revision_usage_sets_ibfk_1` FOREIGN KEY (`content_id`, `site_id`) REFERENCES `content_items` (`content_id`, `site_id`) ON DELETE CASCADE,
  CONSTRAINT `revision_usage_sets_ibfk_2` FOREIGN KEY (`content_id`, `revision`) REFERENCES `article_revisions` (`content_id`, `revision`) ON DELETE CASCADE,
  CONSTRAINT `revision_usage_sets_chk_1` CHECK ((`occurrence_count` > 0))
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `routes` (
  `site_id` binary(16) NOT NULL,
  `host_id` binary(16) NOT NULL,
  `normalized_path` varbinary(512) NOT NULL,
  `content_id` binary(16) NOT NULL,
  `kind` varchar(16) NOT NULL,
  `redirect_status` smallint NOT NULL DEFAULT '308',
  PRIMARY KEY (`site_id`,`host_id`,`normalized_path`),
  KEY `routes_owner_idx` (`content_id`,`site_id`),
  KEY `routes_redirect_listing_idx` (`content_id`,`site_id`,`host_id`,`kind`,`normalized_path`),
  CONSTRAINT `routes_ibfk_1` FOREIGN KEY (`content_id`, `site_id`) REFERENCES `content_items` (`content_id`, `site_id`),
  CONSTRAINT `routes_chk_1` CHECK ((`kind` in ('canonical','redirect'))),
  CONSTRAINT `routes_redirect_status_valid` CHECK (((`redirect_status` in (301,302,307,308)) and ((`kind` = 'redirect') or (`redirect_status` = 308))))
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `schema_gallery_fields` (
  `type_id` binary(16) NOT NULL,
  `schema_version` bigint NOT NULL,
  `field_id` binary(16) NOT NULL,
  PRIMARY KEY (`type_id`,`schema_version`,`field_id`),
  CONSTRAINT `schema_gallery_fields_ibfk_1` FOREIGN KEY (`type_id`, `schema_version`) REFERENCES `schema_versions` (`type_id`, `schema_version`) ON DELETE CASCADE
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `schema_versions` (
  `type_id` binary(16) NOT NULL,
  `schema_version` bigint NOT NULL,
  `definition` json NOT NULL,
  `field_groups` json DEFAULT NULL,
  PRIMARY KEY (`type_id`,`schema_version`),
  CONSTRAINT `schema_versions_ibfk_1` FOREIGN KEY (`type_id`) REFERENCES `content_types` (`type_id`),
  CONSTRAINT `schema_versions_chk_1` CHECK ((`schema_version` > 0))
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `search_settings` (
  `site_id` binary(16) NOT NULL,
  `host_id` binary(16) NOT NULL,
  `version` bigint NOT NULL,
  `mode` varchar(16) NOT NULL,
  `profile_id` varchar(64) NOT NULL,
  PRIMARY KEY (`site_id`,`host_id`),
  CONSTRAINT `search_settings_chk_1` CHECK ((`version` > 0)),
  CONSTRAINT `search_settings_chk_2` CHECK ((`mode` in ('runtime','keyword','hybrid'))),
  CONSTRAINT `search_settings_chk_3` CHECK ((((`mode` = 'hybrid') and (length(`profile_id`) = 64)) or ((`mode` in ('runtime','keyword')) and (length(`profile_id`) = 0))))
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `section_public_approvals` (
  `site_id` binary(16) NOT NULL,
  `content_id` binary(16) NOT NULL,
  `revision` bigint NOT NULL,
  `publisher_id` binary(16) NOT NULL,
  `approved_at` datetime(6) NOT NULL,
  PRIMARY KEY (`site_id`,`content_id`,`revision`),
  KEY `content_id` (`content_id`,`site_id`),
  KEY `content_id_2` (`content_id`,`revision`),
  CONSTRAINT `section_public_approvals_ibfk_1` FOREIGN KEY (`content_id`, `site_id`) REFERENCES `content_items` (`content_id`, `site_id`),
  CONSTRAINT `section_public_approvals_ibfk_2` FOREIGN KEY (`content_id`, `revision`) REFERENCES `article_revisions` (`content_id`, `revision`),
  CONSTRAINT `section_public_approvals_chk_1` CHECK ((`revision` > 0))
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `security_events` (
  `site_id` binary(16) NOT NULL,
  `event_id` binary(16) NOT NULL,
  `kind` varchar(16) NOT NULL,
  `address` varchar(45) NOT NULL,
  `scope` varchar(64) NOT NULL,
  `attempts` int NOT NULL,
  `first_at` datetime(6) NOT NULL,
  `last_at` datetime(6) NOT NULL,
  PRIMARY KEY (`site_id`,`event_id`),
  KEY `security_events_recent` (`site_id`,`last_at`),
  KEY `security_events_address` (`site_id`,`address`,`last_at`),
  CONSTRAINT `security_events_chk_1` CHECK ((`kind` in ('ip_blocked','rate_limited','locked_out'))),
  CONSTRAINT `security_events_chk_2` CHECK ((`address` <> '')),
  CONSTRAINT `security_events_chk_3` CHECK ((`attempts` > 0)),
  CONSTRAINT `security_events_chk_4` CHECK ((`last_at` >= `first_at`))
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `security_ip_rules` (
  `site_id` binary(16) NOT NULL,
  `rule_id` binary(16) NOT NULL,
  `network` varchar(43) NOT NULL,
  `action` varchar(5) NOT NULL,
  `note` varchar(200) NOT NULL,
  `created_at` datetime(6) NOT NULL,
  `created_by` binary(16) DEFAULT NULL,
  `expires_at` datetime(6) DEFAULT NULL,
  PRIMARY KEY (`site_id`,`rule_id`),
  UNIQUE KEY `security_ip_rules_network` (`site_id`,`network`),
  KEY `security_ip_rules_expiry` (`site_id`,`expires_at`),
  CONSTRAINT `security_ip_rules_chk_1` CHECK ((`network` <> '')),
  CONSTRAINT `security_ip_rules_chk_2` CHECK ((`action` in ('allow','block')))
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `shared_field_editions` (
  `edition_id` binary(16) NOT NULL,
  `site_id` binary(16) NOT NULL,
  `translation_group_id` binary(16) NOT NULL,
  `type_id` binary(16) NOT NULL,
  `schema_version` bigint NOT NULL,
  `fields` json NOT NULL,
  `created_at` datetime(6) NOT NULL,
  PRIMARY KEY (`edition_id`),
  KEY `type_id` (`type_id`,`schema_version`),
  KEY `shared_edition_group` (`translation_group_id`,`site_id`,`type_id`,`created_at`,`edition_id`),
  CONSTRAINT `shared_field_editions_ibfk_1` FOREIGN KEY (`translation_group_id`, `site_id`, `type_id`) REFERENCES `translation_groups` (`translation_group_id`, `site_id`, `type_id`),
  CONSTRAINT `shared_field_editions_ibfk_2` FOREIGN KEY (`type_id`, `schema_version`) REFERENCES `schema_versions` (`type_id`, `schema_version`),
  CONSTRAINT `shared_field_editions_chk_1` CHECK ((`schema_version` > 0))
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `sign_in_limits` (
  `site_id` binary(16) NOT NULL,
  `bucket` binary(32) NOT NULL,
  `attempts` int NOT NULL,
  `expires_at` datetime(6) NOT NULL,
  `scope` varchar(32) DEFAULT NULL,
  `attempt_limit` int DEFAULT NULL,
  PRIMARY KEY (`site_id`,`bucket`),
  KEY `sign_in_limits_expiry` (`expires_at`),
  KEY `sign_in_limits_site_expiry` (`site_id`,`expires_at`,`bucket`),
  CONSTRAINT `sign_in_limits_chk_1` CHECK ((`attempts` >= 0)),
  CONSTRAINT `sign_in_limits_chk_2` CHECK ((`scope` <> '')),
  CONSTRAINT `sign_in_limits_chk_3` CHECK ((`attempt_limit` > 0))
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `site_account_audit` (
  `site_id` binary(16) NOT NULL,
  `audit_id` binary(16) NOT NULL,
  `actor_id` binary(16) DEFAULT NULL,
  `action` varchar(64) NOT NULL,
  `user_id` binary(16) DEFAULT NULL,
  `role_id` varbinary(48) DEFAULT NULL,
  `details` json NOT NULL,
  `created_at` datetime(6) NOT NULL,
  PRIMARY KEY (`site_id`,`audit_id`),
  KEY `site_account_audit_user` (`site_id`,`user_id`,`audit_id`),
  KEY `site_account_audit_role` (`site_id`,`role_id`,`audit_id`),
  KEY `site_id` (`site_id`,`actor_id`),
  CONSTRAINT `site_account_audit_ibfk_1` FOREIGN KEY (`site_id`, `actor_id`) REFERENCES `site_users` (`site_id`, `user_id`),
  CONSTRAINT `site_account_audit_ibfk_2` FOREIGN KEY (`site_id`, `user_id`) REFERENCES `site_users` (`site_id`, `user_id`),
  CONSTRAINT `site_account_audit_chk_1` CHECK ((`action` <> '')),
  CONSTRAINT `site_account_audit_chk_2` CHECK (((json_type(`details`) = 'OBJECT') and (length(`details`) <= 4096)))
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `site_api_key_admission` (
  `site_id` binary(16) NOT NULL,
  `kind` varbinary(16) NOT NULL,
  `event_count` bigint NOT NULL,
  `dropped_count` bigint NOT NULL,
  `updated_at` datetime(6) NOT NULL,
  PRIMARY KEY (`site_id`,`kind`),
  CONSTRAINT `site_api_key_admission_chk_1` CHECK ((`kind` in ('issuance','lifecycle','request'))),
  CONSTRAINT `site_api_key_admission_chk_2` CHECK (((`event_count` >= 0) and (`event_count` <= 8000))),
  CONSTRAINT `site_api_key_admission_chk_3` CHECK (((`dropped_count` >= 0) and (`dropped_count` <= 9007199254740991))),
  CONSTRAINT `site_api_key_admission_chk_4` CHECK ((((`kind` = 'issuance') and (`event_count` = 0) and (`dropped_count` = 0)) or ((`kind` = 'lifecycle') and (`event_count` <= 2000)) or (`kind` = 'request')))
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `site_api_key_events` (
  `site_id` binary(16) NOT NULL,
  `event_id` binary(16) NOT NULL,
  `pool` varbinary(16) NOT NULL,
  `key_id` binary(16) DEFAULT NULL,
  `actor_id` binary(16) DEFAULT NULL,
  `owner_id` binary(16) DEFAULT NULL,
  `operation_id` varbinary(128) NOT NULL,
  `action` varbinary(32) NOT NULL,
  `outcome` varbinary(24) NOT NULL,
  `reason` varbinary(32) NOT NULL,
  `key_version` bigint NOT NULL,
  `target_id` binary(16) DEFAULT NULL,
  `correlation_id` binary(16) NOT NULL,
  `created_at` datetime(6) NOT NULL,
  PRIMARY KEY (`site_id`,`event_id`),
  KEY `site_api_key_events_pool` (`site_id`,`pool`,`created_at`,`event_id`),
  KEY `site_api_key_events_key` (`site_id`,`key_id`,`created_at`,`event_id`),
  CONSTRAINT `site_api_key_event_actions` CHECK ((`action` in ('created','rotated','reduced','revoked','retired','restore_disarmed','owner_erased','read_prepared','save_committed','release_authorized','refused','operation_prepared','operation_committed'))),
  CONSTRAINT `site_api_key_events_chk_1` CHECK ((`pool` in ('lifecycle','request'))),
  CONSTRAINT `site_api_key_events_chk_4` CHECK ((`outcome` in ('committed','prepared','authorized','refused','unknown'))),
  CONSTRAINT `site_api_key_events_chk_5` CHECK ((`reason` in ('','expired','owner_changed','restore','owner_erased','owner_revoked','operator_revoked','scope','credentials','conflict','unavailable','unsupported','origin','transport','ambiguous','invalid'))),
  CONSTRAINT `site_api_key_events_chk_6` CHECK (((`key_version` >= 0) and (`key_version` <= 9007199254740991))),
  CONSTRAINT `site_api_key_events_chk_7` CHECK (((`pool` <> 'lifecycle') or ((`key_id` is not null) and (`owner_id` is not null)))),
  CONSTRAINT `site_api_key_exact_event_operations` CHECK ((length(`operation_id`) <= 128))
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `site_api_keys` (
  `site_id` binary(16) NOT NULL,
  `key_id` binary(16) NOT NULL,
  `owner_id` binary(16) NOT NULL,
  `created_by` binary(16) NOT NULL,
  `name` varchar(80) NOT NULL,
  `secret_digest` varbinary(32) DEFAULT NULL,
  `key_version` bigint NOT NULL,
  `credential_version` bigint NOT NULL,
  `policy_version` int NOT NULL,
  `restore_epoch` binary(16) DEFAULT NULL,
  `scope_locale` varchar(64) DEFAULT NULL,
  `created_at` datetime(6) NOT NULL,
  `updated_at` datetime(6) NOT NULL,
  `expires_at` datetime(6) NOT NULL,
  `revoked_at` datetime(6) DEFAULT NULL,
  `revoked_reason` varbinary(32) NOT NULL,
  `last_used_at` datetime(6) DEFAULT NULL,
  `capabilities` bigint NOT NULL DEFAULT '0',
  PRIMARY KEY (`site_id`,`key_id`),
  KEY `site_api_keys_owner` (`site_id`,`owner_id`,`key_id`),
  CONSTRAINT `site_api_keys_ibfk_1` FOREIGN KEY (`site_id`, `owner_id`) REFERENCES `site_users` (`site_id`, `user_id`),
  CONSTRAINT `site_api_keys_capabilities` CHECK (((`capabilities` between 0 and 8191) and ((`revoked_at` is not null) or (`capabilities` > 0)))),
  CONSTRAINT `site_api_keys_chk_1` CHECK ((length(`name`) <= 320)),
  CONSTRAINT `site_api_keys_chk_10` CHECK (((`last_used_at` is null) or ((`last_used_at` >= `created_at`) and (`last_used_at` <= `expires_at`)))),
  CONSTRAINT `site_api_keys_chk_11` CHECK (((`scope_locale` is null) or (`scope_locale` <> ''))),
  CONSTRAINT `site_api_keys_chk_2` CHECK (((`secret_digest` is null) or (length(`secret_digest`) = 32))),
  CONSTRAINT `site_api_keys_chk_3` CHECK (((`key_version` > 0) and (`key_version` <= 9007199254740991))),
  CONSTRAINT `site_api_keys_chk_4` CHECK ((`credential_version` > 0)),
  CONSTRAINT `site_api_keys_chk_5` CHECK ((`policy_version` = 1)),
  CONSTRAINT `site_api_keys_chk_6` CHECK ((`created_by` = `owner_id`)),
  CONSTRAINT `site_api_keys_chk_7` CHECK (((`updated_at` >= `created_at`) and (`expires_at` > `created_at`))),
  CONSTRAINT `site_api_keys_chk_8` CHECK (((`secret_digest` is null) = (`revoked_at` is not null))),
  CONSTRAINT `site_api_keys_chk_9` CHECK ((((`revoked_at` is null) and (`revoked_reason` = '')) or ((`revoked_at` >= `created_at`) and (`revoked_reason` in ('owner_revoked','operator_revoked','expired','owner_changed','restore','owner_erased')))))
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `site_general_settings` (
  `site_id` binary(16) NOT NULL,
  `version` bigint NOT NULL,
  `time_zone` varchar(64) NOT NULL,
  `date_format` varchar(64) NOT NULL,
  `time_format` varchar(64) NOT NULL,
  `week_start` smallint NOT NULL,
  `admin_email` varchar(254) NOT NULL,
  PRIMARY KEY (`site_id`),
  CONSTRAINT `site_general_settings_chk_1` CHECK ((`version` > 0)),
  CONSTRAINT `site_general_settings_chk_2` CHECK ((`week_start` between 0 and 6))
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `site_installation` (
  `singleton` int NOT NULL,
  `site_id` binary(16) NOT NULL,
  `host_id` binary(16) NOT NULL,
  `post_type_id` binary(16) NOT NULL,
  `page_type_id` binary(16) NOT NULL,
  PRIMARY KEY (`singleton`),
  CONSTRAINT `site_installation_chk_1` CHECK ((`singleton` = 1))
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `site_mail_settings` (
  `site_id` binary(16) NOT NULL,
  `version` bigint NOT NULL,
  `notification_sender` varchar(254) NOT NULL,
  `desk_origin` varchar(255) NOT NULL,
  `locale` varchar(35) NOT NULL,
  `updated_at` datetime(6) NOT NULL,
  `updated_by` binary(16) DEFAULT NULL,
  PRIMARY KEY (`site_id`),
  CONSTRAINT `site_mail_settings_chk_1` CHECK ((`version` > 0)),
  CONSTRAINT `site_mail_settings_chk_2` CHECK ((`locale` <> ''))
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `site_option_editions` (
  `site_id` binary(16) NOT NULL,
  `page_key` varchar(64) NOT NULL,
  `locale` varchar(35) NOT NULL,
  `version` bigint NOT NULL,
  `fields` json NOT NULL,
  PRIMARY KEY (`site_id`,`page_key`,`locale`),
  CONSTRAINT `site_option_editions_ibfk_1` FOREIGN KEY (`site_id`, `page_key`) REFERENCES `site_option_pages` (`site_id`, `page_key`),
  CONSTRAINT `site_option_editions_chk_1` CHECK ((`version` > 0))
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `site_option_pages` (
  `site_id` binary(16) NOT NULL,
  `page_key` varchar(64) NOT NULL,
  `title` varchar(160) NOT NULL,
  `version` bigint NOT NULL,
  `definition` json NOT NULL,
  PRIMARY KEY (`site_id`,`page_key`),
  CONSTRAINT `site_option_pages_chk_1` CHECK ((`version` > 0))
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `site_roles` (
  `site_id` binary(16) NOT NULL,
  `role_id` varbinary(48) NOT NULL,
  `label` varchar(128) NOT NULL,
  `capabilities` smallint NOT NULL,
  `version` bigint NOT NULL,
  PRIMARY KEY (`site_id`,`role_id`),
  CONSTRAINT `site_roles_area_capabilities` CHECK ((`capabilities` between 0 and 8191)),
  CONSTRAINT `site_roles_chk_2` CHECK ((`version` > 0))
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `site_seo_noindex_types` (
  `site_id` binary(16) NOT NULL,
  `type_key` varbinary(64) NOT NULL,
  PRIMARY KEY (`site_id`,`type_key`),
  CONSTRAINT `site_seo_noindex_types_settings` FOREIGN KEY (`site_id`) REFERENCES `site_seo_settings` (`site_id`) ON DELETE CASCADE
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `site_seo_settings` (
  `site_id` binary(16) NOT NULL,
  `version` bigint NOT NULL,
  `definition` json NOT NULL,
  PRIMARY KEY (`site_id`),
  CONSTRAINT `site_seo_settings_chk_1` CHECK ((`version` > 0))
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
  `version` bigint NOT NULL,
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
  CONSTRAINT `site_user_grant_changes_version` CHECK ((((`version` = 1) and (`before_role` = '') and (`before_locale` = '')) or ((`version` > 1) and (`before_role` <> ''))))
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `site_user_preferences` (
  `site_id` binary(16) NOT NULL,
  `user_id` binary(16) NOT NULL,
  `preference_key` varchar(32) NOT NULL,
  `version` bigint NOT NULL,
  `preferences` json NOT NULL,
  PRIMARY KEY (`site_id`,`user_id`,`preference_key`),
  CONSTRAINT `site_user_preferences_ibfk_1` FOREIGN KEY (`site_id`, `user_id`) REFERENCES `site_users` (`site_id`, `user_id`) ON DELETE CASCADE,
  CONSTRAINT `site_user_preferences_chk_1` CHECK ((`version` > 0))
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `site_user_recovery` (
  `site_id` binary(16) NOT NULL,
  `user_id` binary(16) NOT NULL,
  `email` varchar(254) NOT NULL,
  `token_digest` binary(32) DEFAULT NULL,
  `expires_at` datetime(6) DEFAULT NULL,
  `credential_version` bigint DEFAULT NULL,
  `mail_id` binary(16) DEFAULT NULL,
  PRIMARY KEY (`site_id`,`user_id`),
  UNIQUE KEY `site_user_recovery_token` (`site_id`,`token_digest`),
  UNIQUE KEY `site_user_recovery_mail` (`site_id`,`mail_id`),
  CONSTRAINT `site_user_recovery_ibfk_1` FOREIGN KEY (`site_id`, `user_id`) REFERENCES `site_users` (`site_id`, `user_id`) ON DELETE CASCADE,
  CONSTRAINT `site_user_recovery_chk_1` CHECK ((length(`email`) between 1 and 254)),
  CONSTRAINT `site_user_recovery_chk_2` CHECK ((`credential_version` > 0)),
  CONSTRAINT `site_user_recovery_chk_3` CHECK ((((`token_digest` is null) and (`expires_at` is null) and (`credential_version` is null) and (`mail_id` is null)) or ((`token_digest` is not null) and (`expires_at` is not null) and (`credential_version` is not null) and (`mail_id` is not null))))
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `site_user_recovery_codes` (
  `site_id` binary(16) NOT NULL,
  `user_id` binary(16) NOT NULL,
  `code_digest` binary(32) NOT NULL,
  PRIMARY KEY (`site_id`,`user_id`,`code_digest`),
  CONSTRAINT `site_user_recovery_codes_ibfk_1` FOREIGN KEY (`site_id`, `user_id`) REFERENCES `site_user_totp` (`site_id`, `user_id`) ON DELETE CASCADE
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;

CREATE TABLE `site_user_recovery_confirmations` (
  `site_id` binary(16) NOT NULL,
  `user_id` binary(16) NOT NULL,
  `email` varchar(254) NOT NULL,
  `token_digest` binary(32) NOT NULL,
  `credential_version` bigint NOT NULL,
  `expires_at` datetime(6) NOT NULL,
  `mail_id` binary(16) NOT NULL,
  PRIMARY KEY (`site_id`,`user_id`),
  UNIQUE KEY `site_user_recovery_confirmation_token` (`site_id`,`token_digest`),
  UNIQUE KEY `site_user_recovery_confirmation_mail` (`site_id`,`mail_id`),
  CONSTRAINT `site_user_recovery_confirmations_ibfk_1` FOREIGN KEY (`site_id`, `user_id`) REFERENCES `site_users` (`site_id`, `user_id`) ON DELETE CASCADE,
  CONSTRAINT `site_user_recovery_confirmations_chk_1` CHECK ((length(`email`) between 1 and 254)),
  CONSTRAINT `site_user_recovery_confirmations_chk_2` CHECK ((`credential_version` > 0))
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `site_user_totp` (
  `site_id` binary(16) NOT NULL,
  `user_id` binary(16) NOT NULL,
  `sealed_seed` varbinary(512) NOT NULL,
  `last_counter` bigint NOT NULL,
  PRIMARY KEY (`site_id`,`user_id`),
  CONSTRAINT `site_user_totp_ibfk_1` FOREIGN KEY (`site_id`, `user_id`) REFERENCES `site_users` (`site_id`, `user_id`) ON DELETE CASCADE,
  CONSTRAINT `site_user_totp_chk_1` CHECK ((length(`sealed_seed`) > 0)),
  CONSTRAINT `site_user_totp_chk_2` CHECK ((`last_counter` >= 0))
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;

CREATE TABLE `site_users` (
  `site_id` binary(16) NOT NULL,
  `user_id` binary(16) NOT NULL,
  `username` varbinary(64) DEFAULT NULL,
  `password_verifier` varchar(128) NOT NULL,
  `credential_version` bigint NOT NULL DEFAULT '1',
  `role` varchar(16) DEFAULT NULL,
  `locale` varbinary(64) NOT NULL,
  `custom_role` varbinary(48) DEFAULT NULL,
  `erased_at` datetime(6) DEFAULT NULL,
  PRIMARY KEY (`site_id`,`user_id`),
  UNIQUE KEY `site_id` (`site_id`,`username`),
  KEY `site_users_custom_role_idx` (`site_id`,`custom_role`),
  CONSTRAINT `site_users_custom_role_fk` FOREIGN KEY (`site_id`, `custom_role`) REFERENCES `site_roles` (`site_id`, `role_id`),
  CONSTRAINT `site_users_builtin_roles` CHECK ((`role` in ('admin','editor','translator','publisher'))),
  CONSTRAINT `site_users_chk_1` CHECK ((`credential_version` > 0)),
  CONSTRAINT `site_users_erasure_state` CHECK ((((`erased_at` is null) and (`username` is not null) and (`username` <> '') and (`password_verifier` <> '') and ((`role` is null) <> (`custom_role` is null))) or ((`erased_at` is not null) and (`username` is null) and (`password_verifier` = '') and (`role` is null) and (`custom_role` is null) and (`locale` = ''))))
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `storage_upgrades` (
  `upgrade_key` varchar(64) NOT NULL,
  `completed_at` datetime(6) DEFAULT NULL,
  PRIMARY KEY (`upgrade_key`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `taxonomy_field_editions` (
  `site_id` binary(16) NOT NULL,
  `kind` varbinary(16) NOT NULL,
  `group_key` varbinary(64) NOT NULL,
  `term_id` binary(16) NOT NULL,
  `locale` varbinary(35) NOT NULL,
  `version` bigint NOT NULL,
  `fields` json NOT NULL,
  PRIMARY KEY (`site_id`,`kind`,`group_key`,`term_id`,`locale`),
  KEY `site_id` (`site_id`,`locale`,`term_id`),
  KEY `site_id_2` (`site_id`,`term_id`,`kind`),
  CONSTRAINT `taxonomy_field_editions_ibfk_1` FOREIGN KEY (`site_id`, `kind`, `group_key`) REFERENCES `taxonomy_field_groups` (`site_id`, `kind`, `group_key`),
  CONSTRAINT `taxonomy_field_editions_ibfk_2` FOREIGN KEY (`site_id`, `locale`, `term_id`) REFERENCES `taxonomy_localizations` (`site_id`, `locale`, `term_id`),
  CONSTRAINT `taxonomy_field_editions_ibfk_3` FOREIGN KEY (`site_id`, `term_id`, `kind`) REFERENCES `taxonomy_terms` (`site_id`, `term_id`, `kind`),
  CONSTRAINT `taxonomy_field_editions_chk_1` CHECK ((`kind` in ('category','tag'))),
  CONSTRAINT `taxonomy_field_editions_chk_2` CHECK ((`version` > 0))
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `taxonomy_field_groups` (
  `site_id` binary(16) NOT NULL,
  `kind` varbinary(16) NOT NULL,
  `group_key` varbinary(64) NOT NULL,
  `title` varchar(160) NOT NULL,
  `version` bigint NOT NULL,
  `definition` json NOT NULL,
  PRIMARY KEY (`site_id`,`kind`,`group_key`),
  CONSTRAINT `taxonomy_field_groups_chk_1` CHECK ((`kind` in ('category','tag'))),
  CONSTRAINT `taxonomy_field_groups_chk_2` CHECK ((`version` > 0))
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
  `kind` varbinary(16) NOT NULL,
  `parent_id` binary(16) DEFAULT NULL,
  PRIMARY KEY (`site_id`,`term_id`),
  UNIQUE KEY `site_id` (`site_id`,`term_id`,`kind`),
  KEY `taxonomy_term_parent_idx` (`site_id`,`parent_id`,`kind`),
  CONSTRAINT `taxonomy_term_parent_fk` FOREIGN KEY (`site_id`, `parent_id`, `kind`) REFERENCES `taxonomy_terms` (`site_id`, `term_id`, `kind`),
  CONSTRAINT `taxonomy_terms_chk_1` CHECK ((`kind` in ('category','tag')))
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `term_assignments` (
  `site_id` binary(16) NOT NULL,
  `content_id` binary(16) NOT NULL,
  `revision` bigint NOT NULL,
  `term_id` binary(16) NOT NULL,
  PRIMARY KEY (`content_id`,`revision`,`term_id`),
  KEY `content_id` (`content_id`,`site_id`),
  KEY `term_assignments_term` (`site_id`,`term_id`,`content_id`,`revision`),
  CONSTRAINT `term_assignments_ibfk_1` FOREIGN KEY (`content_id`, `revision`) REFERENCES `article_revisions` (`content_id`, `revision`),
  CONSTRAINT `term_assignments_ibfk_2` FOREIGN KEY (`content_id`, `site_id`) REFERENCES `content_items` (`content_id`, `site_id`),
  CONSTRAINT `term_assignments_ibfk_3` FOREIGN KEY (`site_id`, `term_id`) REFERENCES `taxonomy_terms` (`site_id`, `term_id`),
  CONSTRAINT `term_assignments_chk_1` CHECK ((`revision` > 0))
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `theme_activations` (
  `site_id` binary(16) NOT NULL,
  `generation` bigint NOT NULL,
  `theme_id` varchar(128) NOT NULL,
  `theme_version` varchar(128) NOT NULL,
  `release_digest` varchar(64) NOT NULL,
  `actor_id` binary(16) DEFAULT NULL,
  `activated_at` datetime(6) DEFAULT NULL,
  PRIMARY KEY (`site_id`,`generation`),
  CONSTRAINT `theme_activations_chk_1` CHECK ((`generation` > 0))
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
  `base_version` bigint NOT NULL,
  `target_version` bigint NOT NULL,
  `phase` varchar(16) NOT NULL,
  `cursor_content_id` binary(16) DEFAULT NULL,
  PRIMARY KEY (`type_id`),
  KEY `type_id` (`type_id`,`base_version`),
  KEY `type_id_2` (`type_id`,`target_version`),
  CONSTRAINT `type_schema_updates_ibfk_1` FOREIGN KEY (`type_id`, `base_version`) REFERENCES `schema_versions` (`type_id`, `schema_version`),
  CONSTRAINT `type_schema_updates_ibfk_2` FOREIGN KEY (`type_id`, `target_version`) REFERENCES `schema_versions` (`type_id`, `schema_version`),
  CONSTRAINT `type_schema_updates_chk_1` CHECK ((`phase` in ('build','cleanup'))),
  CONSTRAINT `type_schema_updates_chk_2` CHECK ((`target_version` = (`base_version` + 1)))
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `user_field_editions` (
  `site_id` binary(16) NOT NULL,
  `user_id` binary(16) NOT NULL,
  `group_key` varbinary(64) NOT NULL,
  `version` bigint NOT NULL,
  `fields` json NOT NULL,
  PRIMARY KEY (`site_id`,`user_id`,`group_key`),
  KEY `user_field_editions_group_idx` (`site_id`,`group_key`,`user_id`),
  CONSTRAINT `user_field_editions_ibfk_1` FOREIGN KEY (`site_id`, `user_id`) REFERENCES `site_users` (`site_id`, `user_id`),
  CONSTRAINT `user_field_editions_ibfk_2` FOREIGN KEY (`site_id`, `group_key`) REFERENCES `user_field_groups` (`site_id`, `group_key`),
  CONSTRAINT `user_field_editions_chk_1` CHECK ((`version` > 0))
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `user_field_groups` (
  `site_id` binary(16) NOT NULL,
  `group_key` varbinary(64) NOT NULL,
  `title` varchar(160) NOT NULL,
  `version` bigint NOT NULL,
  `definition` json NOT NULL,
  PRIMARY KEY (`site_id`,`group_key`),
  CONSTRAINT `user_field_groups_chk_1` CHECK ((`version` > 0))
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `user_sessions` (
  `site_id` binary(16) NOT NULL,
  `user_id` binary(16) NOT NULL,
  `token_digest` binary(32) NOT NULL,
  `credential_version` bigint NOT NULL,
  `expires_at` datetime(6) NOT NULL,
  PRIMARY KEY (`site_id`,`token_digest`),
  KEY `user_sessions_user` (`site_id`,`user_id`),
  KEY `user_sessions_user_expiry` (`site_id`,`user_id`,`expires_at`),
  CONSTRAINT `user_sessions_ibfk_1` FOREIGN KEY (`site_id`, `user_id`) REFERENCES `site_users` (`site_id`, `user_id`) ON DELETE CASCADE,
  CONSTRAINT `user_sessions_chk_1` CHECK ((`credential_version` > 0))
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `wordpress_event_feed_identities` (
  `site_id` binary(16) NOT NULL,
  `host_id` binary(16) NOT NULL,
  `content_id` binary(16) NOT NULL,
  `rss_guid` varbinary(2048) NOT NULL,
  `rss_permalink` tinyint(1) NOT NULL,
  `atom_id` varbinary(2048) NOT NULL,
  PRIMARY KEY (`content_id`,`site_id`,`host_id`),
  UNIQUE KEY `site_id` (`site_id`,`host_id`,`rss_guid`),
  UNIQUE KEY `site_id_2` (`site_id`,`host_id`,`atom_id`),
  CONSTRAINT `wordpress_event_feed_identities_ibfk_1` FOREIGN KEY (`site_id`, `host_id`) REFERENCES `wordpress_event_feed_imports` (`site_id`, `host_id`),
  CONSTRAINT `wordpress_event_feed_identities_ibfk_2` FOREIGN KEY (`content_id`, `site_id`) REFERENCES `content_items` (`content_id`, `site_id`),
  CONSTRAINT `wordpress_event_feed_identities_ibfk_3` FOREIGN KEY (`content_id`) REFERENCES `wordpress_import_items` (`content_id`),
  CONSTRAINT `wordpress_event_feed_identities_chk_1` CHECK ((`rss_permalink` in (true,false)))
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `wordpress_event_feed_imports` (
  `site_id` binary(16) NOT NULL,
  `host_id` binary(16) NOT NULL,
  `type_id` binary(16) NOT NULL,
  `source_key` varbinary(128) NOT NULL,
  `atom_feed_id` varbinary(2048) NOT NULL,
  `field_map` json NOT NULL,
  PRIMARY KEY (`site_id`,`host_id`),
  KEY `type_id` (`type_id`,`site_id`),
  CONSTRAINT `wordpress_event_feed_imports_ibfk_1` FOREIGN KEY (`type_id`, `site_id`) REFERENCES `content_types` (`type_id`, `site_id`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `wordpress_feed_identities` (
  `site_id` binary(16) NOT NULL,
  `host_id` binary(16) NOT NULL,
  `content_id` binary(16) NOT NULL,
  `rss_guid` varbinary(2048) NOT NULL,
  `rss_permalink` tinyint(1) NOT NULL,
  `atom_id` varbinary(2048) NOT NULL,
  PRIMARY KEY (`content_id`,`site_id`,`host_id`),
  UNIQUE KEY `site_id` (`site_id`,`host_id`,`rss_guid`),
  UNIQUE KEY `site_id_2` (`site_id`,`host_id`,`atom_id`),
  CONSTRAINT `wordpress_feed_identities_ibfk_1` FOREIGN KEY (`site_id`, `host_id`) REFERENCES `wordpress_feed_imports` (`site_id`, `host_id`),
  CONSTRAINT `wordpress_feed_identities_ibfk_2` FOREIGN KEY (`content_id`, `site_id`) REFERENCES `content_items` (`content_id`, `site_id`),
  CONSTRAINT `wordpress_feed_identities_ibfk_3` FOREIGN KEY (`content_id`) REFERENCES `wordpress_import_items` (`content_id`),
  CONSTRAINT `wordpress_feed_identities_chk_1` CHECK ((length(`rss_guid`) > 0)),
  CONSTRAINT `wordpress_feed_identities_chk_2` CHECK ((`rss_permalink` in (0,1))),
  CONSTRAINT `wordpress_feed_identities_chk_3` CHECK ((length(`atom_id`) > 0))
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `wordpress_feed_imports` (
  `site_id` binary(16) NOT NULL,
  `host_id` binary(16) NOT NULL,
  `type_id` binary(16) NOT NULL,
  `source_key` varbinary(128) NOT NULL,
  `atom_feed_id` varbinary(2048) NOT NULL,
  PRIMARY KEY (`site_id`,`host_id`),
  KEY `type_id` (`type_id`,`site_id`),
  CONSTRAINT `wordpress_feed_imports_ibfk_1` FOREIGN KEY (`type_id`, `site_id`) REFERENCES `content_types` (`type_id`, `site_id`),
  CONSTRAINT `wordpress_feed_imports_chk_1` CHECK ((length(`atom_feed_id`) > 0))
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `wordpress_import_items` (
  `site_id` binary(16) NOT NULL,
  `source_key` varbinary(128) NOT NULL,
  `external_id` bigint NOT NULL,
  `group_key` varbinary(128) NOT NULL,
  `content_id` binary(16) NOT NULL,
  `fingerprint` binary(32) NOT NULL,
  `draft_revision` bigint NOT NULL,
  `content_version` bigint NOT NULL,
  `seo_provider` varchar(9) NOT NULL DEFAULT '',
  `convert_lists` tinyint(1) NOT NULL DEFAULT '0',
  `list_revision` bigint DEFAULT NULL,
  `seo_focus_version` bigint DEFAULT NULL,
  PRIMARY KEY (`site_id`,`source_key`,`external_id`),
  UNIQUE KEY `content_id` (`content_id`),
  KEY `content_id_2` (`content_id`,`site_id`),
  KEY `wordpress_list_revision_fk` (`content_id`,`list_revision`),
  CONSTRAINT `wordpress_import_items_ibfk_1` FOREIGN KEY (`content_id`, `site_id`) REFERENCES `content_items` (`content_id`, `site_id`),
  CONSTRAINT `wordpress_list_revision_fk` FOREIGN KEY (`content_id`, `list_revision`) REFERENCES `article_revisions` (`content_id`, `revision`),
  CONSTRAINT `wordpress_import_items_chk_1` CHECK ((`external_id` > 0)),
  CONSTRAINT `wordpress_import_items_chk_2` CHECK ((`draft_revision` > 0)),
  CONSTRAINT `wordpress_import_items_chk_3` CHECK ((`content_version` > 0)),
  CONSTRAINT `wordpress_import_items_chk_4` CHECK ((`seo_focus_version` > 0))
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `wordpress_revision_attribution` (
  `content_id` binary(16) NOT NULL,
  `revision` bigint NOT NULL,
  `author_id` binary(16) DEFAULT NULL,
  `source_published_at` datetime(6) DEFAULT NULL,
  PRIMARY KEY (`content_id`,`revision`),
  CONSTRAINT `wordpress_revision_attribution_ibfk_1` FOREIGN KEY (`content_id`, `revision`) REFERENCES `article_revisions` (`content_id`, `revision`) ON DELETE CASCADE,
  CONSTRAINT `wordpress_revision_attribution_chk_1` CHECK (((`author_id` is not null) or (`source_published_at` is not null)))
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

SET FOREIGN_KEY_CHECKS=1;

INSERT INTO module_states (module_id, enabled) VALUES ('core.content', TRUE), ('library.resource-tools', TRUE);
