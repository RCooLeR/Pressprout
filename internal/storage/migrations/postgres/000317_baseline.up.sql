-- Pressprout core schema baseline. It replaces migrations 1 through 317, so a new database
-- starts at version 317 and later migrations follow from 318. It was generated from the
-- schema the old chain produced on PostgreSQL 17; the squash commit records the proof that both
-- give the same schema on every supported engine version.

CREATE TABLE analytics_article_days (
    site_id uuid NOT NULL,
    utc_day integer NOT NULL,
    host_id uuid NOT NULL,
    content_id uuid NOT NULL,
    locale character varying(35) NOT NULL COLLATE pg_catalog."C",
    views bigint NOT NULL,
    CONSTRAINT analytics_article_days_views_check CHECK ((views > 0))
);

CREATE TABLE analytics_days (
    site_id uuid NOT NULL,
    utc_day integer NOT NULL,
    host_id uuid NOT NULL,
    views bigint DEFAULT 0 NOT NULL,
    referred_views bigint DEFAULT 0 NOT NULL,
    direct_views bigint DEFAULT 0 NOT NULL,
    internal_views bigint DEFAULT 0 NOT NULL,
    other_referrer_views bigint DEFAULT 0 NOT NULL,
    searches bigint DEFAULT 0 NOT NULL,
    empty_searches bigint DEFAULT 0 NOT NULL,
    other_searches bigint DEFAULT 0 NOT NULL,
    bot_requests bigint DEFAULT 0 NOT NULL,
    listing_views bigint DEFAULT 0 NOT NULL,
    search_views bigint DEFAULT 0 NOT NULL,
    social_views bigint DEFAULT 0 NOT NULL,
    CONSTRAINT analytics_days_bot_requests_check CHECK ((bot_requests >= 0)),
    CONSTRAINT analytics_days_direct_views_check CHECK ((direct_views >= 0)),
    CONSTRAINT analytics_days_empty_searches_check CHECK ((empty_searches >= 0)),
    CONSTRAINT analytics_days_internal_views_check CHECK ((internal_views >= 0)),
    CONSTRAINT analytics_days_listing_views_check CHECK ((listing_views >= 0)),
    CONSTRAINT analytics_days_other_referrer_views_check CHECK ((other_referrer_views >= 0)),
    CONSTRAINT analytics_days_other_searches_check CHECK ((other_searches >= 0)),
    CONSTRAINT analytics_days_referred_views_check CHECK ((referred_views >= 0)),
    CONSTRAINT analytics_days_search_views_check CHECK ((search_views >= 0)),
    CONSTRAINT analytics_days_searches_check CHECK ((searches >= 0)),
    CONSTRAINT analytics_days_social_views_check CHECK ((social_views >= 0)),
    CONSTRAINT analytics_days_views_check CHECK ((views >= 0))
);

CREATE TABLE analytics_listing_days (
    site_id uuid NOT NULL,
    utc_day integer NOT NULL,
    host_id uuid NOT NULL,
    listing_kind character varying(16) NOT NULL,
    listing_ref character varying(129) NOT NULL,
    locale character varying(35) NOT NULL,
    views bigint NOT NULL,
    CONSTRAINT analytics_listing_days_listing_kind_check CHECK ((listing_kind IN ('home', 'archive', 'posts', 'type', 'term'))),
    CONSTRAINT analytics_listing_days_views_check CHECK ((views > 0))
);

CREATE TABLE analytics_referrer_days (
    site_id uuid NOT NULL,
    utc_day integer NOT NULL,
    host_id uuid NOT NULL,
    referrer_host character varying(253) NOT NULL COLLATE pg_catalog."C",
    views bigint NOT NULL,
    CONSTRAINT analytics_referrer_days_referrer_host_check CHECK ((((referrer_host)::text <> ''::text) AND (octet_length((referrer_host)::text) <= 253))),
    CONSTRAINT analytics_referrer_days_views_check CHECK ((views > 0))
);

CREATE TABLE analytics_search_days (
    site_id uuid NOT NULL,
    utc_day integer NOT NULL,
    host_id uuid NOT NULL,
    locale character varying(35) NOT NULL COLLATE pg_catalog."C",
    term character varying(256) NOT NULL COLLATE pg_catalog."C",
    searches bigint NOT NULL,
    empty_searches bigint NOT NULL,
    CONSTRAINT analytics_search_days_check CHECK ((empty_searches <= searches)),
    CONSTRAINT analytics_search_days_empty_searches_check CHECK ((empty_searches >= 0)),
    CONSTRAINT analytics_search_days_searches_check CHECK ((searches > 0)),
    CONSTRAINT analytics_search_days_term_check CHECK ((((term)::text <> ''::text) AND (octet_length((term)::text) <= 256)))
);

CREATE TABLE analytics_settings (
    site_id uuid NOT NULL,
    enabled boolean NOT NULL,
    settings_version bigint NOT NULL,
    updated_at timestamp(6) with time zone NOT NULL,
    not_found_monitor boolean DEFAULT true NOT NULL,
    CONSTRAINT analytics_settings_settings_version_check CHECK ((settings_version > 0))
);

CREATE TABLE article_password_policies (
    site_id uuid NOT NULL,
    content_id uuid NOT NULL,
    host_id uuid NOT NULL,
    canonical_path character varying(512) NOT NULL COLLATE pg_catalog."C",
    revision bigint NOT NULL,
    publication_generation bigint NOT NULL,
    verifier character varying(255) NOT NULL,
    signing_key bytea NOT NULL,
    CONSTRAINT article_password_policies_canonical_path_check CHECK (((octet_length((canonical_path)::text) >= 1) AND (octet_length((canonical_path)::text) <= 512))),
    CONSTRAINT article_password_policies_publication_generation_check CHECK ((publication_generation > 0)),
    CONSTRAINT article_password_policies_revision_check CHECK ((revision > 0)),
    CONSTRAINT article_password_policies_signing_key_check CHECK ((octet_length(signing_key) = 32)),
    CONSTRAINT article_password_policies_verifier_check CHECK (((octet_length((verifier)::text) >= 1) AND (octet_length((verifier)::text) <= 255)))
);

CREATE TABLE article_quality_policies (
    site_id uuid NOT NULL,
    content_id uuid NOT NULL,
    version bigint NOT NULL,
    review_due_at timestamp with time zone,
    source_content_id uuid,
    source_revision bigint,
    CONSTRAINT article_quality_policies_check CHECK ((((source_content_id IS NULL) AND (source_revision IS NULL)) OR ((source_content_id IS NOT NULL) AND (source_revision IS NOT NULL) AND (source_revision > 0) AND (source_content_id <> content_id)))),
    CONSTRAINT article_quality_policies_version_check CHECK ((version > 0))
);

CREATE TABLE article_redirect_removals (
    site_id uuid NOT NULL,
    host_id uuid NOT NULL,
    normalized_path character varying(512) NOT NULL COLLATE pg_catalog."C",
    CONSTRAINT article_redirect_removals_normalized_path_check CHECK ((octet_length((normalized_path)::text) <= 512))
);

CREATE TABLE article_revisions (
    content_id uuid NOT NULL,
    revision bigint NOT NULL,
    type_id uuid NOT NULL,
    schema_version bigint NOT NULL,
    title character varying(1024) NOT NULL,
    slug character varying(512) NOT NULL,
    body text NOT NULL,
    fields jsonb NOT NULL,
    editor_id uuid NOT NULL,
    created_at timestamp(6) with time zone NOT NULL,
    layout_key character varying(64),
    featured_image_version_id uuid,
    has_public_article_links boolean DEFAULT false NOT NULL,
    module_overrides text,
    CONSTRAINT article_revisions_revision_check CHECK ((revision > 0)),
    CONSTRAINT article_revisions_schema_version_check CHECK ((schema_version > 0))
);

CREATE TABLE article_seo_focus (
    site_id uuid NOT NULL,
    content_id uuid NOT NULL,
    version bigint NOT NULL,
    phrases jsonb NOT NULL,
    related jsonb,
    CONSTRAINT article_seo_focus_phrases_check CHECK (((jsonb_typeof(phrases) = 'array'::text) AND (jsonb_array_length(phrases) <= 6))),
    CONSTRAINT article_seo_focus_related_check CHECK (((related IS NULL) OR ((jsonb_typeof(related) = 'array'::text) AND ((jsonb_array_length(related) >= 1) AND (jsonb_array_length(related) <= 32))))),
    CONSTRAINT article_seo_focus_version_check CHECK ((version > 0))
);

CREATE TABLE audit_entries (
    audit_id uuid NOT NULL,
    site_id uuid NOT NULL,
    content_id uuid NOT NULL,
    actor_id uuid NOT NULL,
    action character varying(64) NOT NULL,
    revision bigint NOT NULL,
    publication_generation bigint NOT NULL,
    created_at timestamp(6) with time zone NOT NULL,
    CONSTRAINT audit_entries_publication_generation_check CHECK ((publication_generation > 0)),
    CONSTRAINT audit_entries_revision_check CHECK ((revision > 0))
);

CREATE TABLE block_patterns (
    site_id uuid NOT NULL,
    pattern_id uuid NOT NULL,
    title character varying(200) NOT NULL,
    block_types character varying(2048) NOT NULL COLLATE pg_catalog."C",
    document jsonb NOT NULL,
    created_by uuid NOT NULL,
    created_at timestamp with time zone NOT NULL,
    updated_at timestamp with time zone NOT NULL,
    version bigint NOT NULL,
    CONSTRAINT block_patterns_check CHECK ((updated_at >= created_at)),
    CONSTRAINT block_patterns_title_check CHECK (((title)::text <> ''::text)),
    CONSTRAINT block_patterns_version_check CHECK ((version > 0))
);

CREATE TABLE consent_policies (
    site_id uuid NOT NULL,
    epoch character varying(64) NOT NULL,
    policy_version bigint NOT NULL,
    policy_json text NOT NULL,
    created_at timestamp with time zone NOT NULL,
    CONSTRAINT consent_policies_policy_version_check CHECK ((policy_version > 0))
);

CREATE TABLE consent_receipts (
    site_id uuid NOT NULL,
    event_id character varying(128) NOT NULL,
    receipt_id character varying(128) NOT NULL,
    epoch character varying(64) NOT NULL,
    policy_version bigint NOT NULL,
    receipt_json text NOT NULL,
    received_at timestamp with time zone NOT NULL,
    expires_at timestamp with time zone NOT NULL,
    CONSTRAINT consent_receipts_check CHECK ((expires_at > received_at))
);

CREATE TABLE consent_settings (
    site_id uuid NOT NULL,
    enabled boolean NOT NULL,
    notices_json text NOT NULL,
    choice_ttl_days integer NOT NULL,
    receipt_retention_days integer NOT NULL,
    services_json text NOT NULL,
    settings_version bigint NOT NULL,
    regional_policy_json text,
    vendors_json text,
    CONSTRAINT consent_settings_choice_ttl_days_check CHECK ((choice_ttl_days BETWEEN 1 AND 730)),
    CONSTRAINT consent_settings_receipt_retention_days_check CHECK ((receipt_retention_days BETWEEN 1 AND 3650)),
    CONSTRAINT consent_settings_settings_version_check CHECK ((settings_version BETWEEN 0 AND '4503599627370494'::bigint))
);

CREATE TABLE content_items (
    content_id uuid NOT NULL,
    site_id uuid NOT NULL,
    type_id uuid NOT NULL,
    locale character varying(35) NOT NULL COLLATE pg_catalog."C",
    translation_group_id uuid NOT NULL,
    owner_id uuid NOT NULL,
    draft_revision bigint DEFAULT 0 NOT NULL,
    concurrency_version bigint DEFAULT 1 NOT NULL,
    publication_generation bigint DEFAULT 0 NOT NULL,
    trashed boolean DEFAULT false NOT NULL,
    CONSTRAINT content_items_concurrency_version_check CHECK ((concurrency_version > 0)),
    CONSTRAINT content_items_draft_revision_check CHECK ((draft_revision >= 0)),
    CONSTRAINT content_items_publication_generation_check CHECK ((publication_generation >= 0))
);

CREATE TABLE content_promotion_links (
    site_id uuid NOT NULL,
    source_site_id uuid NOT NULL,
    source_content_id uuid NOT NULL,
    target_content_id uuid NOT NULL,
    source_revision bigint NOT NULL,
    source_document text NOT NULL,
    override_paths text NOT NULL,
    detached boolean DEFAULT false NOT NULL,
    source_kind character varying(16) DEFAULT 'site'::character varying NOT NULL COLLATE pg_catalog."C",
    CONSTRAINT content_promotion_links_source_revision_check CHECK ((source_revision > 0)),
    CONSTRAINT content_promotion_source_kind CHECK ((source_kind IN ('site', 'repository')))
);

CREATE TABLE content_promotion_receipts (
    site_id uuid NOT NULL,
    request_id uuid NOT NULL,
    fingerprint character varying(64) NOT NULL,
    actor_id uuid NOT NULL,
    receipt text NOT NULL
);

CREATE TABLE content_purges (
    site_id uuid NOT NULL,
    content_id uuid NOT NULL,
    type_id uuid NOT NULL,
    locale character varying(35) NOT NULL COLLATE pg_catalog."C",
    translation_group_id uuid NOT NULL,
    owner_id uuid NOT NULL,
    actor_id uuid NOT NULL,
    revisions bigint NOT NULL,
    publication_generation bigint NOT NULL,
    audit_entries bigint NOT NULL,
    first_revision_at timestamp with time zone,
    wordpress_source_key character varying(128) COLLATE pg_catalog."C",
    wordpress_external_id bigint,
    purged_at timestamp with time zone NOT NULL,
    source_kind character varying(16) COLLATE pg_catalog."C",
    source_id uuid,
    source_content_id uuid,
    source_revision bigint,
    CONSTRAINT content_purge_repository_source CHECK ((((source_kind IS NULL) AND (source_id IS NULL) AND (source_content_id IS NULL) AND (source_revision IS NULL)) OR ((source_kind IS NOT NULL) AND ((source_kind)::text = 'repository'::text) AND (source_id IS NOT NULL) AND (source_id <> '00000000-0000-0000-0000-000000000000'::uuid) AND (source_content_id IS NOT NULL) AND (source_content_id <> '00000000-0000-0000-0000-000000000000'::uuid) AND (source_revision IS NOT NULL) AND (source_revision > 0)))),
    CONSTRAINT content_purges_audit_entries_check CHECK ((audit_entries >= 0)),
    CONSTRAINT content_purges_publication_generation_check CHECK ((publication_generation >= 0)),
    CONSTRAINT content_purges_revisions_check CHECK ((revisions >= 0)),
    CONSTRAINT content_purges_wordpress_external_id_check CHECK ((wordpress_external_id > 0))
);

CREATE TABLE content_quality_findings (
    site_id uuid NOT NULL,
    finding_id uuid NOT NULL,
    content_id uuid NOT NULL,
    rule character varying(32) NOT NULL COLLATE pg_catalog."C",
    occurrence character varying(256) NOT NULL COLLATE pg_catalog."C",
    target_path character varying(1024) NOT NULL,
    state character varying(8) NOT NULL,
    finding_version bigint NOT NULL,
    first_revision bigint NOT NULL,
    checked_revision bigint NOT NULL,
    assignee_id uuid,
    opened_at timestamp with time zone NOT NULL,
    checked_at timestamp with time zone NOT NULL,
    resolved_at timestamp with time zone,
    CONSTRAINT content_quality_findings_check CHECK (((((state)::text = 'open'::text) AND (resolved_at IS NULL)) OR (((state)::text = 'resolved'::text) AND (resolved_at IS NOT NULL)))),
    CONSTRAINT content_quality_findings_check1 CHECK ((checked_revision >= first_revision)),
    CONSTRAINT content_quality_findings_finding_version_check CHECK ((finding_version > 0)),
    CONSTRAINT content_quality_findings_first_revision_check CHECK ((first_revision > 0)),
    CONSTRAINT content_quality_findings_state_check CHECK ((state IN ('open', 'resolved')))
);

CREATE TABLE content_quality_pending (
    site_id uuid NOT NULL,
    content_id uuid NOT NULL,
    saved_revision bigint NOT NULL,
    saved_version bigint NOT NULL,
    available_at timestamp with time zone NOT NULL,
    attempts integer NOT NULL,
    lease_token uuid,
    lease_actor uuid,
    CONSTRAINT content_quality_pending_attempts_check CHECK ((attempts BETWEEN 0 AND 16)),
    CONSTRAINT content_quality_pending_check CHECK (((lease_token IS NULL) = (lease_actor IS NULL))),
    CONSTRAINT content_quality_pending_saved_revision_check CHECK ((saved_revision > 0)),
    CONSTRAINT content_quality_pending_saved_version_check CHECK ((saved_version > 0))
);

CREATE TABLE content_search_documents (
    content_id uuid NOT NULL,
    scope character varying(6) NOT NULL,
    revision bigint NOT NULL,
    publication_generation bigint NOT NULL,
    terms_digest bytea NOT NULL,
    excerpt_indexed boolean DEFAULT false NOT NULL,
    field_policy_version bigint DEFAULT 0 NOT NULL,
    field_search_text text,
    CONSTRAINT content_search_documents_field_policy_version_check CHECK ((field_policy_version >= 0)),
    CONSTRAINT content_search_documents_scope_check CHECK (((((scope)::text = 'draft'::text) AND (publication_generation = 0)) OR (((scope)::text = 'public'::text) AND (publication_generation > 0)))),
    CONSTRAINT content_search_documents_terms_digest_check CHECK ((octet_length(terms_digest) = 32))
);

CREATE TABLE content_search_terms (
    content_id uuid NOT NULL,
    scope character varying(6) NOT NULL,
    term bytea NOT NULL,
    CONSTRAINT content_search_terms_term_check CHECK (((octet_length(term) >= 1) AND (octet_length(term) <= 256)))
);

CREATE TABLE content_syndication_keys (
    site_id uuid NOT NULL,
    key_id character varying(64) NOT NULL,
    public_key character varying(64) NOT NULL
);

CREATE TABLE content_syndication_subscriptions (
    site_id uuid NOT NULL,
    content_id uuid NOT NULL,
    source_site_id uuid NOT NULL,
    source_content_id uuid NOT NULL,
    source_locale character varying(35) NOT NULL,
    source_public_key character varying(64) NOT NULL,
    state character varying(16) NOT NULL,
    version bigint NOT NULL,
    latest_generation bigint NOT NULL,
    accepted_generation bigint NOT NULL,
    consented_by uuid NOT NULL,
    CONSTRAINT content_syndication_subscriptions_accepted_generation_check CHECK ((accepted_generation > 0)),
    CONSTRAINT content_syndication_subscriptions_latest_generation_check CHECK ((latest_generation > 0)),
    CONSTRAINT content_syndication_subscriptions_version_check CHECK ((version > 0))
);

CREATE TABLE content_syndication_updates (
    site_id uuid NOT NULL,
    content_id uuid NOT NULL,
    source_generation bigint NOT NULL,
    source_revision bigint NOT NULL,
    kind character varying(10) NOT NULL,
    state character varying(16) NOT NULL,
    payload text NOT NULL,
    fingerprint character varying(64) NOT NULL,
    decision_fingerprint character varying(64),
    submitted_by uuid NOT NULL,
    decided_by uuid,
    receipt text,
    CONSTRAINT content_syndication_updates_source_generation_check CHECK ((source_generation > 0)),
    CONSTRAINT content_syndication_updates_source_revision_check CHECK ((source_revision >= 0))
);

CREATE TABLE content_type_archive_redirects (
    site_id uuid NOT NULL,
    slug character varying(200) NOT NULL COLLATE pg_catalog."C",
    type_id uuid NOT NULL
);

CREATE TABLE content_type_archives (
    site_id uuid NOT NULL,
    type_id uuid NOT NULL,
    enabled boolean NOT NULL,
    slug character varying(200) COLLATE pg_catalog."C",
    CONSTRAINT content_type_archives_check CHECK ((enabled OR (slug IS NULL)))
);

CREATE TABLE content_type_settings (
    site_id uuid NOT NULL,
    type_id uuid NOT NULL,
    version bigint NOT NULL,
    settings jsonb NOT NULL,
    CONSTRAINT content_type_settings_version_check CHECK ((version > 0))
);

CREATE TABLE content_types (
    type_id uuid NOT NULL,
    site_id uuid NOT NULL,
    namespace character varying(64) NOT NULL COLLATE pg_catalog."C",
    api_key character varying(64) NOT NULL COLLATE pg_catalog."C",
    label character varying(255) NOT NULL,
    active_schema_version bigint NOT NULL,
    provisioning_state character varying(16) NOT NULL,
    CONSTRAINT content_types_active_schema_version_check CHECK ((active_schema_version > 0)),
    CONSTRAINT content_types_provisioning_state_check CHECK ((provisioning_state IN ('pending', 'active', 'failed')))
);

CREATE TABLE dependency_generations (
    site_id uuid NOT NULL,
    scope character varying(64) NOT NULL COLLATE pg_catalog."C",
    scope_key character varying(128) NOT NULL COLLATE pg_catalog."C",
    generation bigint NOT NULL,
    CONSTRAINT dependency_generations_generation_check CHECK ((generation > 0))
);

CREATE TABLE discussion_comments (
    site_id uuid NOT NULL,
    content_id uuid NOT NULL,
    comment_id uuid NOT NULL,
    parent_id uuid,
    status character varying(16) NOT NULL COLLATE pg_catalog."C",
    kind character varying(16) NOT NULL COLLATE pg_catalog."C",
    author_name text NOT NULL,
    body text NOT NULL,
    created_at timestamp with time zone NOT NULL,
    version bigint NOT NULL,
    locally_moderated boolean DEFAULT false NOT NULL,
    source_key character varying(128) COLLATE pg_catalog."C",
    source_post_id bigint,
    source_comment_id bigint,
    source_fingerprint bytea,
    CONSTRAINT discussion_comments_check CHECK (((parent_id IS NULL) OR (parent_id <> comment_id))),
    CONSTRAINT discussion_comments_check1 CHECK ((((source_key IS NULL) AND (source_post_id IS NULL) AND (source_comment_id IS NULL) AND (source_fingerprint IS NULL)) OR ((source_key IS NOT NULL) AND (source_post_id IS NOT NULL) AND (source_post_id > 0) AND (source_comment_id IS NOT NULL) AND (source_comment_id > 0) AND (source_fingerprint IS NOT NULL)))),
    CONSTRAINT discussion_comments_kind_check CHECK ((kind IN ('comment', 'pingback', 'trackback'))),
    CONSTRAINT discussion_comments_source_fingerprint_check CHECK ((octet_length(source_fingerprint) = 32)),
    CONSTRAINT discussion_comments_status_check CHECK ((status IN ('approved', 'pending', 'trash', 'spam', 'post_trashed'))),
    CONSTRAINT discussion_comments_version_check CHECK ((version > 0))
);

CREATE TABLE discussion_moderation_audit (
    site_id uuid NOT NULL,
    content_id uuid NOT NULL,
    comment_id uuid NOT NULL,
    version bigint NOT NULL,
    actor_id uuid NOT NULL,
    previous_status character varying(16) NOT NULL COLLATE pg_catalog."C",
    status character varying(16) NOT NULL COLLATE pg_catalog."C",
    created_at timestamp with time zone NOT NULL,
    CONSTRAINT discussion_moderation_audit_previous_status_check CHECK ((previous_status IN ('approved', 'pending', 'trash', 'spam', 'post_trashed'))),
    CONSTRAINT discussion_moderation_audit_status_check CHECK ((status IN ('approved', 'pending', 'trash', 'spam'))),
    CONSTRAINT discussion_moderation_audit_version_check CHECK ((version > 1))
);

CREATE TABLE discussion_policies (
    site_id uuid NOT NULL,
    content_id uuid NOT NULL,
    comments_open boolean NOT NULL,
    version bigint DEFAULT 1 NOT NULL,
    editorial_override boolean DEFAULT false NOT NULL,
    CONSTRAINT discussion_policies_version_check CHECK ((version > 0))
);

CREATE TABLE discussion_policy_audit (
    site_id uuid NOT NULL,
    content_id uuid NOT NULL,
    version bigint NOT NULL,
    actor_id uuid NOT NULL,
    previous_comments_open boolean NOT NULL,
    comments_open boolean NOT NULL,
    created_at timestamp with time zone NOT NULL,
    CONSTRAINT discussion_policy_audit_version_check CHECK ((version > 0))
);

CREATE TABLE discussion_submission_limits (
    site_id uuid NOT NULL,
    window_start bigint NOT NULL,
    bucket_key bytea NOT NULL,
    bucket_counts bytea NOT NULL,
    total integer NOT NULL,
    client_limit smallint DEFAULT 5 NOT NULL,
    site_limit integer DEFAULT 120 NOT NULL,
    policy_version bigint DEFAULT 0 NOT NULL,
    CONSTRAINT discussion_submission_limits_bucket_counts_check CHECK ((octet_length(bucket_counts) = 4096)),
    CONSTRAINT discussion_submission_limits_bucket_key_check CHECK ((octet_length(bucket_key) = 32)),
    CONSTRAINT discussion_submission_limits_check CHECK ((site_limit BETWEEN client_limit AND 100000)),
    CONSTRAINT discussion_submission_limits_client_limit_check CHECK ((client_limit BETWEEN 1 AND 255)),
    CONSTRAINT discussion_submission_limits_policy_version_check CHECK ((policy_version >= 0)),
    CONSTRAINT discussion_submission_limits_total_check CHECK ((total BETWEEN 0 AND 100000))
);

CREATE TABLE discussion_submission_receipts (
    site_id uuid NOT NULL,
    request_id uuid NOT NULL,
    content_id uuid NOT NULL,
    comment_id uuid NOT NULL,
    payload_hash bytea NOT NULL,
    CONSTRAINT discussion_submission_receipts_payload_hash_check CHECK ((octet_length(payload_hash) = 32))
);

CREATE TABLE documentation_import_editions (
    site_id uuid NOT NULL,
    software_release character varying(32) NOT NULL COLLATE pg_catalog."C",
    topic_id character varying(96) NOT NULL COLLATE pg_catalog."C",
    locale character varying(35) NOT NULL COLLATE pg_catalog."C",
    content_id uuid NOT NULL,
    docs_revision bigint NOT NULL,
    facts_digest character varying(64) NOT NULL COLLATE pg_catalog."C",
    source_document text,
    override_paths text,
    purged boolean DEFAULT false NOT NULL,
    CONSTRAINT documentation_import_editions_check CHECK (((purged AND (source_document IS NULL) AND (override_paths IS NULL)) OR ((NOT purged) AND (source_document IS NOT NULL) AND (override_paths IS NOT NULL)))),
    CONSTRAINT documentation_import_editions_docs_revision_check CHECK ((docs_revision > 0))
);

CREATE TABLE documentation_import_receipts (
    site_id uuid NOT NULL,
    request_id uuid NOT NULL,
    fingerprint character varying(64) NOT NULL COLLATE pg_catalog."C",
    actor_id uuid NOT NULL,
    receipt text NOT NULL
);

CREATE TABLE documentation_import_releases (
    site_id uuid NOT NULL,
    software_release character varying(32) NOT NULL COLLATE pg_catalog."C",
    type_id uuid NOT NULL,
    docs_revision bigint NOT NULL,
    bundle_digest character varying(64) NOT NULL COLLATE pg_catalog."C",
    source_commit character varying(40) NOT NULL COLLATE pg_catalog."C",
    generation bigint NOT NULL,
    CONSTRAINT documentation_import_releases_docs_revision_check CHECK ((docs_revision > 0)),
    CONSTRAINT documentation_import_releases_generation_check CHECK ((generation > 0))
);

CREATE TABLE download_account_usage (
    site_id uuid NOT NULL,
    package_id uuid NOT NULL,
    account_id uuid NOT NULL,
    downloads_used bigint DEFAULT 0 NOT NULL,
    CONSTRAINT download_account_usage_downloads_used_check CHECK ((downloads_used >= 0))
);

CREATE TABLE download_audit (
    site_id uuid NOT NULL,
    audit_id uuid NOT NULL,
    package_id uuid NOT NULL,
    grant_id uuid,
    event_name character varying(24) NOT NULL,
    range_requested boolean NOT NULL,
    status_code integer,
    bytes_written bigint,
    occurred_at timestamp with time zone NOT NULL
);

CREATE TABLE download_grants (
    site_id uuid NOT NULL,
    grant_id uuid NOT NULL,
    package_id uuid NOT NULL,
    version_id uuid NOT NULL,
    generation bigint NOT NULL,
    request_digest character(64) NOT NULL,
    token_digest character(64) NOT NULL,
    expires_at timestamp with time zone NOT NULL,
    revoked boolean NOT NULL,
    download_limit bigint DEFAULT 0 NOT NULL,
    downloads_used bigint DEFAULT 0 NOT NULL,
    account_id uuid,
    CONSTRAINT download_grants_generation_check CHECK ((generation > 0))
);

CREATE TABLE download_package_files (
    site_id uuid NOT NULL,
    package_id uuid NOT NULL,
    version_id uuid NOT NULL,
    notes character varying(4096) DEFAULT ''::character varying NOT NULL,
    notes_revision bigint DEFAULT 0 NOT NULL,
    CONSTRAINT download_package_files_notes_check CHECK ((octet_length((notes)::text) <= 4096)),
    CONSTRAINT download_package_files_notes_revision_check CHECK ((notes_revision >= 0))
);

CREATE TABLE download_package_passwords (
    site_id uuid NOT NULL,
    package_id uuid NOT NULL,
    version bigint NOT NULL,
    verifier character varying(255),
    signing_key bytea,
    CONSTRAINT download_package_passwords_check CHECK ((((verifier IS NULL) AND (signing_key IS NULL)) OR ((verifier IS NOT NULL) AND (signing_key IS NOT NULL) AND (octet_length(signing_key) = 32)))),
    CONSTRAINT download_package_passwords_version_check CHECK ((version > 0))
);

CREATE TABLE download_package_terms (
    site_id uuid NOT NULL,
    package_id uuid NOT NULL,
    version bigint NOT NULL,
    terms_text text NOT NULL,
    CONSTRAINT download_package_terms_terms_text_check CHECK ((octet_length(terms_text) <= 16384)),
    CONSTRAINT download_package_terms_version_check CHECK ((version > 0))
);

CREATE TABLE download_packages (
    site_id uuid NOT NULL,
    package_id uuid NOT NULL,
    label character varying(255) NOT NULL,
    content_id uuid,
    publication_generation bigint,
    expires_at timestamp with time zone,
    generation bigint NOT NULL,
    grant_quota bigint NOT NULL,
    grants_issued bigint NOT NULL,
    revoked boolean NOT NULL,
    terms_version bigint DEFAULT 0 NOT NULL,
    terms_required boolean DEFAULT false NOT NULL,
    download_limit bigint DEFAULT 0 NOT NULL,
    account_download_limit bigint DEFAULT 0 NOT NULL,
    revision bigint DEFAULT 1 NOT NULL,
    CONSTRAINT download_packages_account_download_limit_check CHECK ((account_download_limit >= 0)),
    CONSTRAINT download_packages_check CHECK ((((content_id IS NULL) AND (publication_generation IS NULL)) OR ((content_id IS NOT NULL) AND (publication_generation IS NOT NULL) AND (publication_generation > 0)))),
    CONSTRAINT download_packages_generation_check CHECK ((generation > 0)),
    CONSTRAINT download_packages_grant_quota_check CHECK ((grant_quota >= 0)),
    CONSTRAINT download_packages_grants_issued_check CHECK ((grants_issued >= 0)),
    CONSTRAINT download_packages_revision_check CHECK ((revision > 0)),
    CONSTRAINT download_packages_terms_version_check CHECK ((terms_version >= 0))
);

CREATE TABLE download_terms_acceptances (
    site_id uuid NOT NULL,
    package_id uuid NOT NULL,
    grant_id uuid NOT NULL,
    version bigint NOT NULL,
    accepted_at timestamp(6) with time zone NOT NULL,
    CONSTRAINT download_terms_acceptances_version_check CHECK ((version > 0))
);

CREATE TABLE editorial_campaign_members (
    site_id uuid NOT NULL,
    campaign_id uuid NOT NULL,
    content_id uuid NOT NULL,
    locale character varying(35) NOT NULL,
    title character varying(1024) NOT NULL,
    intent text NOT NULL
);

CREATE TABLE editorial_campaigns (
    site_id uuid NOT NULL,
    campaign_id uuid NOT NULL,
    host_id uuid NOT NULL,
    proposer_id uuid NOT NULL,
    title character varying(255) NOT NULL,
    fingerprint character varying(64) NOT NULL,
    proposed_at timestamp with time zone NOT NULL,
    publisher_id uuid,
    authorized_at timestamp with time zone,
    receipt text,
    CONSTRAINT editorial_campaigns_check CHECK ((((publisher_id IS NULL) AND (authorized_at IS NULL) AND (receipt IS NULL)) OR ((publisher_id IS NOT NULL) AND (authorized_at IS NOT NULL) AND (receipt IS NOT NULL))))
);

CREATE TABLE editorial_mcp_connections (
    site_id uuid NOT NULL,
    actor_id uuid NOT NULL,
    content_id uuid NOT NULL,
    connection_id uuid NOT NULL,
    token_digest bytea NOT NULL,
    session_digest bytea NOT NULL,
    content_version bigint NOT NULL,
    draft_revision bigint NOT NULL,
    share_text boolean NOT NULL,
    share_seo boolean NOT NULL,
    share_media boolean NOT NULL,
    expires_at timestamp with time zone NOT NULL,
    proposal text,
    share_artwork boolean DEFAULT false NOT NULL,
    artwork_decision character varying(9) DEFAULT ''::character varying NOT NULL,
    CONSTRAINT editorial_mcp_artwork_decision CHECK ((((artwork_decision)::text = ''::text) OR (share_artwork AND (proposal IS NOT NULL) AND (artwork_decision IN ('approved', 'dismissed'))))),
    CONSTRAINT editorial_mcp_connections_content_version_check CHECK ((content_version > 0)),
    CONSTRAINT editorial_mcp_connections_draft_revision_check CHECK ((draft_revision > 0)),
    CONSTRAINT editorial_mcp_connections_session_digest_check CHECK ((octet_length(session_digest) = 32)),
    CONSTRAINT editorial_mcp_connections_token_digest_check CHECK ((octet_length(token_digest) = 32)),
    CONSTRAINT editorial_mcp_scope CHECK ((share_text OR share_seo OR share_media OR share_artwork))
);

CREATE TABLE editorial_review_comments (
    comment_id uuid NOT NULL,
    site_id uuid NOT NULL,
    review_id uuid NOT NULL,
    request_id uuid NOT NULL,
    author_id uuid NOT NULL,
    body text NOT NULL,
    created_at timestamp with time zone NOT NULL,
    CONSTRAINT editorial_review_comments_body_check CHECK (((octet_length(body) >= 1) AND (octet_length(body) <= 4000)))
);

CREATE TABLE editorial_reviews (
    review_id uuid NOT NULL,
    site_id uuid NOT NULL,
    content_id uuid NOT NULL,
    revision bigint NOT NULL,
    requester_id uuid NOT NULL,
    reviewer_id uuid,
    state character varying(20) NOT NULL,
    version bigint NOT NULL,
    request_note text NOT NULL,
    decision_note text NOT NULL,
    requested_at timestamp with time zone NOT NULL,
    decided_by uuid,
    decided_at timestamp with time zone,
    CONSTRAINT editorial_reviews_check CHECK (((reviewer_id IS NULL) OR (reviewer_id <> requester_id))),
    CONSTRAINT editorial_reviews_check1 CHECK (((decided_by IS NULL) OR ((decided_by <> requester_id) AND ((reviewer_id IS NULL) OR (decided_by = reviewer_id))))),
    CONSTRAINT editorial_reviews_check2 CHECK (((((state)::text = 'pending'::text) AND (version = 1) AND (decided_by IS NULL) AND (decided_at IS NULL) AND (decision_note = ''::text)) OR ((state IN ('approved', 'changes_requested')) AND (version = 2) AND (decided_by IS NOT NULL) AND (decided_at IS NOT NULL)))),
    CONSTRAINT editorial_reviews_decision_note_check CHECK ((octet_length(decision_note) <= 4000)),
    CONSTRAINT editorial_reviews_request_note_check CHECK ((octet_length(request_note) <= 4000)),
    CONSTRAINT editorial_reviews_revision_check CHECK ((revision > 0))
);

CREATE TABLE editorial_writing_guides (
    site_id uuid NOT NULL,
    locale character varying(35) NOT NULL COLLATE pg_catalog."C",
    instructions text NOT NULL,
    version bigint NOT NULL,
    CONSTRAINT editorial_writing_guides_instructions_check CHECK ((octet_length(instructions) <= 4096)),
    CONSTRAINT editorial_writing_guides_version_check CHECK ((version > 0))
);

CREATE TABLE federated_attempts (
    site_id uuid NOT NULL,
    attempt_digest bytea NOT NULL,
    expires_at timestamp with time zone NOT NULL,
    CONSTRAINT federated_attempts_attempt_digest_check CHECK ((octet_length(attempt_digest) = 32))
);

CREATE TABLE federated_identities (
    site_id uuid NOT NULL,
    user_id uuid NOT NULL,
    identity_digest bytea NOT NULL,
    CONSTRAINT federated_identities_identity_digest_check CHECK ((octet_length(identity_digest) = 32))
);

CREATE TABLE form_notification_actions (
    site_id uuid NOT NULL,
    action_key character varying(63) NOT NULL COLLATE pg_catalog."C",
    version bigint NOT NULL,
    sender character varying(254) NOT NULL,
    recipient character varying(254) NOT NULL,
    subject text NOT NULL,
    CONSTRAINT form_notification_actions_version_check CHECK ((version > 0))
);

CREATE TABLE form_submissions (
    site_id uuid NOT NULL,
    form_key character varying(63) NOT NULL COLLATE pg_catalog."C",
    submission_id uuid NOT NULL,
    form_version bigint NOT NULL,
    type_id uuid NOT NULL,
    schema_version bigint NOT NULL,
    fields jsonb NOT NULL,
    fingerprint character(64) NOT NULL COLLATE pg_catalog."C",
    created_at timestamp with time zone NOT NULL,
    submission_locale character varying(35) DEFAULT ''::character varying NOT NULL COLLATE pg_catalog."C",
    promoted_content_id uuid,
    CONSTRAINT form_submissions_form_version_check CHECK ((form_version > 0))
);

CREATE TABLE hybrid_type_upgrades (
    type_id uuid NOT NULL,
    last_content_id uuid,
    last_revision bigint DEFAULT 0 NOT NULL,
    definitions_done boolean DEFAULT false NOT NULL,
    original_definition json,
    completed_at timestamp(6) with time zone
);

CREATE TABLE image_description_terms (
    site_id uuid NOT NULL,
    version_id uuid NOT NULL,
    term bytea NOT NULL,
    CONSTRAINT image_description_terms_term_check CHECK (((octet_length(term) >= 1) AND (octet_length(term) <= 2048)))
);

CREATE TABLE image_descriptions (
    site_id uuid NOT NULL,
    version_id uuid NOT NULL,
    description text NOT NULL,
    revision bigint NOT NULL,
    CONSTRAINT image_descriptions_description_check CHECK ((octet_length(description) <= 1024)),
    CONSTRAINT image_descriptions_revision_check CHECK ((revision > 0))
);

CREATE TABLE image_job_daily_limits (
    site_id uuid NOT NULL,
    day_utc character(10) NOT NULL,
    jobs_created bigint NOT NULL,
    CONSTRAINT image_job_daily_limits_jobs_created_check CHECK ((jobs_created BETWEEN 0 AND 1000))
);

CREATE TABLE image_jobs (
    site_id uuid NOT NULL,
    job_id uuid NOT NULL,
    actor_id uuid NOT NULL,
    fingerprint character(64) NOT NULL COLLATE pg_catalog."C",
    provider_fingerprint character(64) NOT NULL COLLATE pg_catalog."C",
    model character varying(200) NOT NULL,
    prompt text NOT NULL,
    provider_id character varying(128) NOT NULL,
    state character varying(20) NOT NULL,
    outcome_code character varying(64) NOT NULL,
    created_at timestamp with time zone NOT NULL,
    updated_at timestamp with time zone NOT NULL,
    available_at timestamp with time zone NOT NULL,
    lease_owner uuid,
    lease_token uuid,
    version_id uuid,
    CONSTRAINT image_jobs_check CHECK ((((state)::text = 'completed'::text) = (version_id IS NOT NULL))),
    CONSTRAINT image_jobs_check1 CHECK (((lease_owner IS NULL) = (lease_token IS NULL))),
    CONSTRAINT image_jobs_state_check CHECK ((state IN ('queued', 'leased', 'submitting', 'running', 'cancel_requested', 'completed', 'failed', 'cancelled', 'uncertain')))
);

CREATE TABLE import_jobs (
    site_id uuid NOT NULL,
    job_id uuid NOT NULL,
    kind character varying(16) NOT NULL,
    state character varying(16) NOT NULL,
    phase character varying(16) NOT NULL,
    actor_id uuid NOT NULL,
    host_id uuid NOT NULL,
    publish boolean NOT NULL,
    path_templates boolean NOT NULL,
    has_uploads boolean NOT NULL,
    source_name character varying(255) NOT NULL,
    items_total bigint NOT NULL,
    items_done bigint NOT NULL,
    attempts integer NOT NULL,
    problem character varying(1024) NOT NULL,
    report text,
    lease_owner uuid,
    lease_expires_at timestamp(6) with time zone,
    created_at timestamp(6) with time zone NOT NULL,
    started_at timestamp(6) with time zone,
    updated_at timestamp(6) with time zone NOT NULL,
    finished_at timestamp(6) with time zone,
    CONSTRAINT import_jobs_attempts_check CHECK ((attempts >= 0)),
    CONSTRAINT import_jobs_items_done_check CHECK ((items_done >= 0)),
    CONSTRAINT import_jobs_items_total_check CHECK ((items_total >= 0)),
    CONSTRAINT import_jobs_kind_check CHECK (((kind)::text = 'wordpress'::text)),
    CONSTRAINT import_jobs_phase_check CHECK ((phase IN ('waiting', 'unpacking', 'importing'))),
    CONSTRAINT import_jobs_state_check CHECK ((state IN ('queued', 'running', 'stopping', 'stopped', 'completed', 'failed', 'discarded')))
);

CREATE TABLE mail_attempts (
    site_id uuid NOT NULL,
    mail_id uuid NOT NULL,
    attempt integer NOT NULL,
    started_at timestamp with time zone NOT NULL,
    finished_at timestamp with time zone,
    outcome character varying(10) NOT NULL,
    outcome_code character varying(32) NOT NULL,
    connection_key character varying(32),
    provider character varying(8) COLLATE pg_catalog."C",
    provider_receipt character varying(256) COLLATE pg_catalog."C",
    postmark_generation bigint,
    postmark_server_id bigint,
    postmark_stream character varying(80) COLLATE pg_catalog."C",
    postmark_recipient_digest character(64) COLLATE pg_catalog."C",
    CONSTRAINT mail_attempt_receipt_pair CHECK ((((provider IS NULL) AND (provider_receipt IS NULL)) OR ((provider IS NOT NULL) AND (provider IN ('ses', 'postmark', 'mailgun', 'sendgrid')) AND (provider_receipt IS NOT NULL) AND ((provider_receipt)::text <> ''::text) AND ((outcome)::text = 'accepted'::text)))),
    CONSTRAINT mail_attempts_attempt_check CHECK ((attempt > 0)),
    CONSTRAINT postmark_attempt_binding CHECK ((((postmark_generation IS NULL) AND (postmark_server_id IS NULL) AND (postmark_stream IS NULL) AND (postmark_recipient_digest IS NULL)) OR ((postmark_generation IS NOT NULL) AND (postmark_generation > 0) AND (postmark_server_id IS NOT NULL) AND (postmark_server_id > 0) AND (postmark_stream IS NOT NULL) AND ((postmark_stream)::text <> ''::text) AND (postmark_recipient_digest IS NOT NULL) AND (postmark_recipient_digest <> ''::bpchar))))
);

CREATE TABLE mail_failure_alerts (
    site_id uuid NOT NULL,
    mail_id uuid NOT NULL,
    mail_attempt integer NOT NULL,
    event_id uuid NOT NULL,
    outcome character varying(7) NOT NULL,
    detected_at timestamp with time zone NOT NULL,
    delivery_state character varying(9) NOT NULL,
    delivery_attempts integer NOT NULL,
    available_at timestamp with time zone NOT NULL,
    lease_token uuid,
    CONSTRAINT mail_failure_alerts_check CHECK (((((delivery_state)::text = 'leased'::text) AND (lease_token IS NOT NULL)) OR (((delivery_state)::text <> 'leased'::text) AND (lease_token IS NULL)))),
    CONSTRAINT mail_failure_alerts_delivery_attempts_check CHECK ((delivery_attempts >= 0)),
    CONSTRAINT mail_failure_alerts_delivery_state_check CHECK ((delivery_state IN ('ready', 'leased', 'delivered'))),
    CONSTRAINT mail_failure_alerts_mail_attempt_check CHECK ((mail_attempt >= 0)),
    CONSTRAINT mail_failure_alerts_outcome_check CHECK ((outcome IN ('failed', 'unknown')))
);

CREATE TABLE mail_intents (
    site_id uuid NOT NULL,
    mail_id uuid NOT NULL,
    key_digest character(64) NOT NULL,
    fingerprint character(64) NOT NULL,
    sender character varying(254) NOT NULL,
    recipient character varying(254) NOT NULL,
    subject character varying(512) NOT NULL,
    message_body text NOT NULL,
    locale character varying(35) NOT NULL,
    template_version character varying(64) NOT NULL,
    initiating_action character varying(64) NOT NULL,
    created_at timestamp with time zone NOT NULL,
    retain_until timestamp with time zone NOT NULL,
    available_at timestamp with time zone NOT NULL,
    state character varying(10) NOT NULL,
    attempts integer NOT NULL,
    retry_base integer NOT NULL,
    lease_token uuid,
    submission_started boolean NOT NULL,
    outcome_code character varying(32) NOT NULL,
    recipient_digest character(64) COLLATE pg_catalog."C",
    CONSTRAINT mail_intents_attempts_check CHECK ((attempts >= 0)),
    CONSTRAINT mail_intents_check CHECK ((retry_base BETWEEN 0 AND attempts)),
    CONSTRAINT mail_intents_check1 CHECK (((((state)::text = 'leased'::text) AND (lease_token IS NOT NULL)) OR (((state)::text <> 'leased'::text) AND (lease_token IS NULL)))),
    CONSTRAINT mail_intents_recipient_digest_check CHECK ((recipient_digest <> ''::bpchar)),
    CONSTRAINT mail_intents_state_check CHECK ((state IN ('queued', 'leased', 'accepted', 'failed', 'unknown')))
);

CREATE TABLE mail_reconciliations (
    site_id uuid NOT NULL,
    mail_id uuid NOT NULL,
    decision_id uuid NOT NULL,
    attempt integer NOT NULL,
    actor_id uuid,
    resolution character varying(8) NOT NULL,
    decided_at timestamp with time zone NOT NULL,
    CONSTRAINT mail_reconciliations_attempt_check CHECK ((attempt >= 0)),
    CONSTRAINT mail_reconciliations_resolution_check CHECK ((resolution IN ('accepted', 'failed', 'resend')))
);

CREATE TABLE mail_routes (
    site_id uuid NOT NULL,
    version bigint NOT NULL,
    document text NOT NULL,
    updated_at timestamp with time zone NOT NULL,
    updated_by uuid,
    CONSTRAINT mail_routes_document_check CHECK (((octet_length(document) >= 2) AND (octet_length(document) <= 262144))),
    CONSTRAINT mail_routes_version_check CHECK ((version > 0))
);

CREATE TABLE mail_templates (
    site_id uuid NOT NULL,
    notification character varying(64) NOT NULL COLLATE pg_catalog."C",
    locale character varying(35) NOT NULL COLLATE pg_catalog."C",
    version bigint NOT NULL,
    subject character varying(200) NOT NULL,
    body text NOT NULL,
    updated_at timestamp with time zone NOT NULL,
    updated_by uuid,
    CONSTRAINT mail_templates_body_check CHECK (((body <> ''::text) AND (octet_length(body) <= 16384))),
    CONSTRAINT mail_templates_subject_check CHECK (((subject)::text <> ''::text)),
    CONSTRAINT mail_templates_version_check CHECK ((version > 0))
);

CREATE TABLE mail_worker_reports (
    site_id uuid NOT NULL,
    worker_id uuid NOT NULL,
    started_at timestamp with time zone NOT NULL,
    reported_at timestamp with time zone NOT NULL,
    transport text NOT NULL,
    CONSTRAINT mail_worker_reports_transport_check CHECK (((octet_length(transport) >= 2) AND (octet_length(transport) <= 16384)))
);

CREATE TABLE measurement_settings (
    site_id uuid NOT NULL,
    enabled boolean NOT NULL,
    measurement_id character varying(34) NOT NULL,
    settings_version bigint NOT NULL,
    CONSTRAINT measurement_settings_check CHECK (((NOT enabled) OR ((measurement_id)::text <> ''::text))),
    CONSTRAINT measurement_settings_settings_version_check CHECK (((settings_version > 0) AND (settings_version <= '9007199254740991'::bigint)))
);

CREATE TABLE media_rights (
    site_id uuid NOT NULL,
    version_id uuid NOT NULL,
    territory character varying(6) NOT NULL COLLATE pg_catalog."C",
    rights_revision bigint NOT NULL,
    is_current boolean NOT NULL,
    creator character varying(255) NOT NULL,
    credit character varying(255) NOT NULL,
    license character varying(255) NOT NULL,
    source character varying(1024) NOT NULL,
    use_scope character varying(1024) NOT NULL,
    valid_from timestamp with time zone,
    expires_at timestamp with time zone,
    changed_by uuid NOT NULL,
    changed_at timestamp with time zone NOT NULL,
    CONSTRAINT media_rights_check CHECK (((valid_from IS NULL) OR (expires_at IS NULL) OR (valid_from < expires_at))),
    CONSTRAINT media_rights_rights_revision_check CHECK ((rights_revision > 0))
);

CREATE TABLE media_texts (
    site_id uuid NOT NULL,
    version_id uuid NOT NULL,
    locale character varying(35) NOT NULL COLLATE pg_catalog."C",
    alt text NOT NULL,
    caption text NOT NULL,
    revision bigint NOT NULL,
    CONSTRAINT media_texts_alt_check CHECK ((octet_length(alt) <= 2048)),
    CONSTRAINT media_texts_caption_check CHECK ((octet_length(caption) <= 8192)),
    CONSTRAINT media_texts_revision_check CHECK ((revision > 0))
);

CREATE TABLE module_projections (
    site_id uuid NOT NULL,
    consumer character varying(64) NOT NULL COLLATE pg_catalog."C",
    content_id uuid NOT NULL,
    projection_version bigint NOT NULL,
    publication_generation bigint NOT NULL,
    revision bigint NOT NULL,
    projection_data text NOT NULL,
    CONSTRAINT module_projections_projection_version_check CHECK ((projection_version > 0)),
    CONSTRAINT module_projections_publication_generation_check CHECK ((publication_generation > 0)),
    CONSTRAINT module_projections_revision_check CHECK ((revision >= 0))
);

CREATE TABLE module_states (
    module_id character varying(48) NOT NULL COLLATE pg_catalog."C",
    enabled boolean NOT NULL,
    generation bigint DEFAULT 1 NOT NULL,
    package_version character varying(29) DEFAULT ''::character varying NOT NULL COLLATE pg_catalog."C",
    package_digest character varying(64) DEFAULT ''::character varying NOT NULL COLLATE pg_catalog."C",
    dependencies text,
    CONSTRAINT module_states_check CHECK (((((package_version)::text = ''::text) AND ((package_digest)::text = ''::text)) OR (((package_version)::text <> ''::text) AND (char_length((package_digest)::text) = 64)))),
    CONSTRAINT module_states_check1 CHECK ((((module_id)::text <> 'core.content'::text) OR enabled)),
    CONSTRAINT module_states_generation_check CHECK ((generation > 0))
);

CREATE TABLE navigation_locations (
    site_id uuid NOT NULL,
    locale character varying(35) NOT NULL COLLATE pg_catalog."C",
    location character varying(64) NOT NULL COLLATE pg_catalog."C",
    menu_key character varying(64) NOT NULL COLLATE pg_catalog."C"
);

CREATE TABLE navigation_menu_audit (
    site_id uuid NOT NULL,
    locale character varying(35) NOT NULL COLLATE pg_catalog."C",
    menu_key character varying(64) NOT NULL COLLATE pg_catalog."C",
    version bigint NOT NULL,
    actor_id uuid NOT NULL,
    definition jsonb NOT NULL,
    created_at timestamp with time zone NOT NULL,
    CONSTRAINT navigation_menu_audit_version_check CHECK ((version > 0))
);

CREATE TABLE navigation_menu_targets (
    site_id uuid NOT NULL,
    content_id uuid NOT NULL,
    locale character varying(35) NOT NULL COLLATE pg_catalog."C",
    menu_key character varying(64) NOT NULL COLLATE pg_catalog."C"
);

CREATE TABLE navigation_menu_term_targets (
    site_id uuid NOT NULL,
    term_id uuid NOT NULL,
    locale character varying(35) NOT NULL COLLATE pg_catalog."C",
    menu_key character varying(64) NOT NULL COLLATE pg_catalog."C"
);

CREATE TABLE navigation_menus (
    site_id uuid NOT NULL,
    locale character varying(35) NOT NULL COLLATE pg_catalog."C",
    menu_key character varying(64) NOT NULL COLLATE pg_catalog."C",
    version bigint NOT NULL,
    definition jsonb NOT NULL,
    name character varying(160) DEFAULT ''::character varying NOT NULL,
    CONSTRAINT navigation_menus_version_check CHECK ((version > 0))
);

CREATE TABLE network_directory (
    primary_site_id uuid NOT NULL,
    operator_id uuid
);

CREATE TABLE network_provisions (
    primary_site_id uuid NOT NULL,
    provision_key character varying(48) NOT NULL COLLATE pg_catalog."C",
    site_id uuid NOT NULL,
    completed boolean DEFAULT false NOT NULL,
    destination_fingerprint bytea,
    CONSTRAINT network_provisions_check CHECK (((NOT completed) OR (destination_fingerprint IS NOT NULL))),
    CONSTRAINT network_provisions_destination_fingerprint_check CHECK (((destination_fingerprint IS NULL) OR (octet_length(destination_fingerprint) = 32)))
);

CREATE TABLE network_site_origins (
    origin character varying(267) NOT NULL COLLATE pg_catalog."C",
    primary_site_id uuid NOT NULL,
    site_id uuid NOT NULL,
    origin_role character varying(8) NOT NULL,
    CONSTRAINT network_site_origins_origin_role_check CHECK (((((origin_role)::text = 'public'::text) AND (octet_length((origin_role)::text) = 6)) OR (((origin_role)::text = 'desk'::text) AND (octet_length((origin_role)::text) = 4))))
);

CREATE TABLE network_sites (
    primary_site_id uuid NOT NULL,
    site_id uuid NOT NULL,
    host_id uuid NOT NULL,
    display_name character varying(120) NOT NULL,
    version bigint NOT NULL,
    CONSTRAINT network_sites_version_check CHECK ((version > 0))
);

CREATE TABLE news_publication_dates (
    site_id uuid NOT NULL,
    content_id uuid NOT NULL,
    first_public_at timestamp(6) with time zone
);

CREATE TABLE not_found_days (
    site_id uuid NOT NULL,
    host_id uuid NOT NULL,
    utc_day integer NOT NULL
);

CREATE TABLE not_found_hits (
    site_id uuid NOT NULL,
    host_id uuid NOT NULL,
    utc_day integer NOT NULL,
    normalized_path character varying(512) NOT NULL COLLATE pg_catalog."C",
    hits bigint NOT NULL,
    last_seen timestamp(6) with time zone NOT NULL,
    CONSTRAINT not_found_hits_normalized_path_check CHECK ((octet_length((normalized_path)::text) <= 512))
);

CREATE TABLE outbox (
    event_id uuid NOT NULL,
    event_name character varying(128) NOT NULL,
    event_version bigint NOT NULL,
    site_id uuid NOT NULL,
    content_id uuid NOT NULL,
    revision bigint NOT NULL,
    publication_generation bigint NOT NULL,
    payload jsonb NOT NULL,
    created_at timestamp(6) with time zone NOT NULL,
    CONSTRAINT outbox_event_version_check CHECK ((event_version > 0)),
    CONSTRAINT outbox_publication_generation_check CHECK ((publication_generation > 0)),
    CONSTRAINT outbox_revision_check CHECK ((revision > 0))
);

CREATE TABLE outbox_deliveries (
    site_id uuid NOT NULL,
    event_id uuid NOT NULL,
    consumer character varying(64) NOT NULL COLLATE pg_catalog."C",
    state character varying(9) NOT NULL,
    attempts integer NOT NULL,
    available_at timestamp with time zone NOT NULL,
    lease_owner uuid,
    lease_token uuid,
    failure_reason character varying(32) NOT NULL,
    CONSTRAINT outbox_deliveries_attempts_check CHECK ((attempts >= 0)),
    CONSTRAINT outbox_deliveries_check CHECK (((((state)::text = 'leased'::text) AND (lease_owner IS NOT NULL) AND (lease_token IS NOT NULL)) OR (((state)::text <> 'leased'::text) AND (lease_owner IS NULL) AND (lease_token IS NULL)))),
    CONSTRAINT outbox_deliveries_state_check CHECK ((state IN ('ready', 'leased', 'completed', 'failed')))
);

CREATE TABLE pattern_redirect_withdrawals (
    site_id uuid NOT NULL,
    host_id uuid NOT NULL,
    normalized_path character varying(512) NOT NULL COLLATE pg_catalog."C",
    CONSTRAINT pattern_redirect_withdrawals_normalized_path_check CHECK ((octet_length((normalized_path)::text) <= 512))
);

CREATE TABLE pattern_redirects (
    site_id uuid NOT NULL,
    host_id uuid NOT NULL,
    locale character varying(35) NOT NULL COLLATE pg_catalog."C",
    source_prefix character varying(512) NOT NULL COLLATE pg_catalog."C",
    target_prefix character varying(512) NOT NULL COLLATE pg_catalog."C",
    status integer NOT NULL,
    version bigint NOT NULL,
    active boolean NOT NULL,
    CONSTRAINT pattern_redirects_source_prefix_check CHECK ((octet_length((source_prefix)::text) <= 512)),
    CONSTRAINT pattern_redirects_status_check CHECK ((status = ANY (ARRAY[301, 302, 307, 308]))),
    CONSTRAINT pattern_redirects_target_prefix_check CHECK ((octet_length((target_prefix)::text) <= 512)),
    CONSTRAINT pattern_redirects_version_check CHECK ((version > 0))
);

CREATE TABLE postmark_event_sources (
    site_id uuid NOT NULL,
    generation bigint NOT NULL,
    enabled boolean NOT NULL,
    server_id bigint NOT NULL,
    stream character varying(80) NOT NULL COLLATE pg_catalog."C",
    recipient_key_fingerprint character(64) NOT NULL COLLATE pg_catalog."C",
    auth_fingerprint character(64) NOT NULL COLLATE pg_catalog."C",
    updated_at timestamp with time zone NOT NULL,
    CONSTRAINT postmark_event_sources_generation_check CHECK ((generation > 0)),
    CONSTRAINT postmark_event_sources_server_id_check CHECK ((server_id > 0))
);

CREATE TABLE postmark_event_traces (
    site_id uuid NOT NULL,
    generation bigint NOT NULL,
    trace_digest character(64) NOT NULL COLLATE pg_catalog."C",
    event_id uuid NOT NULL
);

CREATE TABLE postmark_events (
    site_id uuid NOT NULL,
    event_id uuid NOT NULL,
    generation bigint NOT NULL,
    semantic_key character(64) NOT NULL COLLATE pg_catalog."C",
    kind character varying(16) NOT NULL COLLATE pg_catalog."C",
    provider_receipt character varying(36) NOT NULL COLLATE pg_catalog."C",
    recipient_digest character(64) NOT NULL COLLATE pg_catalog."C",
    bounce_type integer,
    occurred_at timestamp with time zone NOT NULL,
    received_at timestamp with time zone NOT NULL,
    next_attempt_at timestamp with time zone NOT NULL,
    expires_at timestamp with time zone NOT NULL,
    state character varying(16) NOT NULL COLLATE pg_catalog."C",
    mail_id uuid,
    attempt integer,
    CONSTRAINT postmark_events_check CHECK ((((mail_id IS NULL) AND (attempt IS NULL)) OR ((mail_id IS NOT NULL) AND (attempt IS NOT NULL) AND (attempt > 0)))),
    CONSTRAINT postmark_events_generation_check CHECK ((generation > 0)),
    CONSTRAINT postmark_events_kind_check CHECK ((kind IN ('delivery', 'bounce', 'complaint'))),
    CONSTRAINT postmark_events_state_check CHECK ((state IN ('pending', 'matched', 'unmatched', 'ambiguous')))
);

CREATE TABLE pressprout_restore_state (
    singleton integer NOT NULL,
    site_id character varying(36) NOT NULL,
    cache_epoch character varying(36) NOT NULL,
    runtime_digest character(64) NOT NULL,
    phase character varying(10) NOT NULL,
    CONSTRAINT pressprout_restore_state_phase_check CHECK ((phase IN ('restoring', 'verified', 'ready'))),
    CONSTRAINT pressprout_restore_state_singleton_check CHECK ((singleton = 1))
);

CREATE TABLE preview_grants (
    site_id uuid NOT NULL,
    session_digest bytea NOT NULL,
    token_digest bytea NOT NULL,
    preview_id uuid NOT NULL,
    content_id uuid NOT NULL,
    revision bigint NOT NULL,
    locale character varying(64) NOT NULL COLLATE pg_catalog."C",
    theme_generation bigint NOT NULL,
    theme_id character varying(128) NOT NULL COLLATE pg_catalog."C",
    theme_version character varying(128) NOT NULL COLLATE pg_catalog."C",
    theme_digest character varying(64) NOT NULL,
    expires_at timestamp with time zone NOT NULL,
    flexible_row_id uuid,
    site_title character varying(120) DEFAULT ''::character varying NOT NULL,
    tagline character varying(280) DEFAULT ''::character varying NOT NULL,
    CONSTRAINT preview_grants_revision_check CHECK ((revision > 0)),
    CONSTRAINT preview_grants_theme_generation_check CHECK ((theme_generation >= 0)),
    CONSTRAINT preview_grants_token_digest_check CHECK ((octet_length(token_digest) = 32))
);

CREATE TABLE private_blob_releases (
    checksum character(64) NOT NULL COLLATE pg_catalog."C",
    released_at timestamp with time zone NOT NULL,
    CONSTRAINT private_blob_releases_checksum_check CHECK ((checksum ~ '^[0-9a-f]{64}$'::text))
);

CREATE TABLE private_file_versions (
    site_id uuid NOT NULL,
    version_id uuid NOT NULL,
    file_id uuid NOT NULL,
    checksum character(64) NOT NULL,
    byte_length bigint NOT NULL,
    detected_type character varying(128) NOT NULL,
    display_name character varying(255) NOT NULL,
    created_at timestamp with time zone NOT NULL,
    editorial boolean DEFAULT false NOT NULL,
    CONSTRAINT private_file_versions_byte_length_check CHECK ((byte_length > 0))
);

CREATE TABLE public_featured_media (
    site_id uuid NOT NULL,
    version_id uuid NOT NULL,
    checksum character(64) NOT NULL,
    byte_length bigint NOT NULL,
    width integer NOT NULL,
    height integer NOT NULL,
    CONSTRAINT public_featured_media_byte_length_check CHECK ((byte_length > 0)),
    CONSTRAINT public_featured_media_height_check CHECK ((height > 0)),
    CONSTRAINT public_featured_media_width_check CHECK ((width > 0))
);

CREATE TABLE public_forms (
    site_id uuid NOT NULL,
    form_key character varying(63) NOT NULL COLLATE pg_catalog."C",
    version bigint NOT NULL,
    type_id uuid NOT NULL,
    schema_version bigint NOT NULL,
    definition jsonb NOT NULL,
    window_minute bigint NOT NULL,
    window_count integer NOT NULL,
    CONSTRAINT public_forms_version_check CHECK ((version > 0)),
    CONSTRAINT public_forms_window_count_check CHECK ((window_count >= 0))
);

CREATE TABLE public_inline_media (
    site_id uuid NOT NULL,
    version_id uuid NOT NULL,
    checksum character(64) NOT NULL,
    byte_length bigint NOT NULL,
    width integer NOT NULL,
    height integer NOT NULL,
    CONSTRAINT public_inline_media_byte_length_check CHECK ((byte_length > 0)),
    CONSTRAINT public_inline_media_height_check CHECK ((height > 0)),
    CONSTRAINT public_inline_media_width_check CHECK ((width > 0))
);

CREATE TABLE publication_event_journal (
    site_id uuid NOT NULL,
    event_id uuid NOT NULL,
    recorded_at timestamp with time zone NOT NULL
);

CREATE TABLE publication_schedules (
    schedule_id uuid NOT NULL,
    site_id uuid NOT NULL,
    content_id uuid NOT NULL,
    actor_id uuid NOT NULL,
    host_id uuid NOT NULL,
    locale character varying(64) NOT NULL,
    revision bigint NOT NULL,
    normalized_path character varying(512) NOT NULL COLLATE pg_catalog."C",
    visibility character varying(8) NOT NULL,
    due_at timestamp with time zone NOT NULL,
    display_timezone character varying(64) NOT NULL,
    generation bigint NOT NULL,
    state character varying(10) NOT NULL,
    failure_reason character varying(32) NOT NULL,
    publication_generation bigint NOT NULL,
    action character varying(8) DEFAULT 'publish'::character varying NOT NULL,
    expected_public_revision bigint DEFAULT 0 NOT NULL,
    expected_publication_generation bigint DEFAULT 0 NOT NULL,
    end_at timestamp with time zone,
    window_started_at timestamp with time zone,
    withdrawal_event_id uuid,
    campaign_launch boolean DEFAULT false NOT NULL,
    CONSTRAINT publication_schedules_generation_check CHECK ((generation > 0)),
    CONSTRAINT publication_schedules_publication_generation_check CHECK ((publication_generation >= 0)),
    CONSTRAINT publication_schedules_revision_check CHECK ((revision > 0)),
    CONSTRAINT publication_schedules_state_check CHECK ((state IN ('pending', 'completed', 'canceled', 'failed'))),
    CONSTRAINT publication_schedules_visibility_check CHECK ((visibility IN ('public', 'private')))
);

CREATE TABLE published_field_values (
    content_id uuid NOT NULL,
    type_id uuid NOT NULL,
    revision bigint NOT NULL,
    publication_generation bigint NOT NULL,
    value_id uuid NOT NULL,
    field_id uuid NOT NULL,
    parent_value_id uuid,
    row_id uuid,
    ordinal bigint NOT NULL,
    state character varying(16) NOT NULL,
    kind character varying(32) NOT NULL,
    layout character varying(64),
    text_value text,
    integer_value bigint,
    decimal_value numeric(38,12),
    boolean_value boolean,
    date_value date,
    instant_value timestamp(6) with time zone,
    reference_value uuid,
    "json_value" text,
    currency character varying(3),
    text_hash bytea,
    CONSTRAINT published_field_values_bool_check CHECK (((boolean_value IS NULL) OR (boolean_value = false) OR (boolean_value = true))),
    CONSTRAINT published_field_values_hash_check CHECK (((((kind)::text = 'text'::text) AND ((state)::text = 'scalar'::text) AND (text_hash IS NOT NULL)) OR ((((kind)::text <> 'text'::text) OR ((state)::text <> 'scalar'::text)) AND (text_hash IS NULL)))),
    CONSTRAINT published_field_values_ordinal_check CHECK ((ordinal >= 0)),
    CONSTRAINT published_field_values_shape_check CHECK (((((state)::text = 'null'::text) AND (row_id IS NULL) AND (layout IS NULL) AND (currency IS NULL) AND (text_value IS NULL) AND (integer_value IS NULL) AND (decimal_value IS NULL) AND (boolean_value IS NULL) AND (date_value IS NULL) AND (instant_value IS NULL) AND (reference_value IS NULL) AND ("json_value" IS NULL)) OR (((state)::text = 'container'::text) AND (row_id IS NOT NULL) AND (layout IS NOT NULL) AND (currency IS NULL) AND (text_value IS NULL) AND (integer_value IS NULL) AND (decimal_value IS NULL) AND (boolean_value IS NULL) AND (date_value IS NULL) AND (instant_value IS NULL) AND (reference_value IS NULL) AND ("json_value" IS NULL)) OR (((state)::text = 'scalar'::text) AND (row_id IS NULL) AND (layout IS NULL) AND ((((((((
CASE
    WHEN (text_value IS NULL) THEN 0
    ELSE 1
END +
CASE
    WHEN (integer_value IS NULL) THEN 0
    ELSE 1
END) +
CASE
    WHEN (decimal_value IS NULL) THEN 0
    ELSE 1
END) +
CASE
    WHEN (boolean_value IS NULL) THEN 0
    ELSE 1
END) +
CASE
    WHEN (date_value IS NULL) THEN 0
    ELSE 1
END) +
CASE
    WHEN (instant_value IS NULL) THEN 0
    ELSE 1
END) +
CASE
    WHEN (reference_value IS NULL) THEN 0
    ELSE 1
END) +
CASE
    WHEN ("json_value" IS NULL) THEN 0
    ELSE 1
END) = 1) AND ((((kind)::text = 'text'::text) AND (text_value IS NOT NULL)) OR (((kind)::text = 'integer'::text) AND (integer_value IS NOT NULL)) OR ((((kind)::text = 'decimal'::text) OR ((kind)::text = 'price'::text)) AND (decimal_value IS NOT NULL)) OR (((kind)::text = 'boolean'::text) AND (boolean_value IS NOT NULL)) OR (((kind)::text = 'date'::text) AND (date_value IS NOT NULL)) OR (((kind)::text = 'instant'::text) AND (instant_value IS NOT NULL)) OR (((kind)::text = 'reference'::text) AND (reference_value IS NOT NULL)) OR (((kind)::text = 'json'::text) AND ("json_value" IS NOT NULL))) AND ((((kind)::text = 'price'::text) AND (currency IS NOT NULL)) OR (((kind)::text <> 'price'::text) AND (currency IS NULL))))))
);

CREATE TABLE published_items (
    content_id uuid NOT NULL,
    site_id uuid NOT NULL,
    type_id uuid NOT NULL,
    locale character varying(35) NOT NULL COLLATE pg_catalog."C",
    revision bigint NOT NULL,
    title character varying(1024) NOT NULL,
    host_id uuid NOT NULL,
    canonical_path character varying(512) NOT NULL COLLATE pg_catalog."C",
    visibility character varying(16) NOT NULL,
    published_at timestamp(6) with time zone NOT NULL,
    publication_generation bigint NOT NULL,
    noindex boolean DEFAULT false NOT NULL,
    updated_at timestamp(6) with time zone,
    noimageindex boolean,
    wordpress_feed_member boolean DEFAULT true NOT NULL,
    excerpt text,
    sticky boolean DEFAULT false NOT NULL,
    CONSTRAINT published_items_canonical_path_check CHECK ((octet_length((canonical_path)::text) <= 512)),
    CONSTRAINT published_items_publication_generation_check CHECK ((publication_generation > 0)),
    CONSTRAINT published_items_revision_check CHECK ((revision > 0)),
    CONSTRAINT published_items_visibility_check CHECK ((visibility IN ('public', 'private')))
);

CREATE TABLE reading_posts_pages (
    site_id uuid NOT NULL,
    host_id uuid NOT NULL,
    locale character varying(35) NOT NULL COLLATE pg_catalog."C",
    content_id uuid NOT NULL
);

CREATE TABLE reading_settings (
    site_id uuid NOT NULL,
    host_id uuid NOT NULL,
    version bigint NOT NULL,
    default_locale character varying(35) NOT NULL COLLATE pg_catalog."C",
    locales jsonb NOT NULL,
    posts_per_page integer DEFAULT 20 NOT NULL,
    feed_items integer DEFAULT 20 NOT NULL,
    feed_content character varying(7) DEFAULT 'links'::character varying NOT NULL COLLATE pg_catalog."C",
    CONSTRAINT reading_settings_feed_content_check CHECK ((feed_content IN ('links', 'excerpt', 'full'))),
    CONSTRAINT reading_settings_feed_items_check CHECK ((feed_items BETWEEN 1 AND 100)),
    CONSTRAINT reading_settings_locales_check CHECK (((jsonb_typeof(locales) = 'array'::text) AND ((jsonb_array_length(locales) >= 1) AND (jsonb_array_length(locales) <= 32)))),
    CONSTRAINT reading_settings_posts_per_page_check CHECK ((posts_per_page BETWEEN 1 AND 100)),
    CONSTRAINT reading_settings_version_check CHECK ((version > 0))
);

CREATE TABLE reading_site_profiles (
    site_id uuid NOT NULL,
    host_id uuid NOT NULL,
    locale character varying(35) NOT NULL COLLATE pg_catalog."C",
    site_title character varying(120) NOT NULL,
    tagline character varying(280) NOT NULL,
    CONSTRAINT reading_site_profiles_check CHECK (((octet_length((site_title)::text) > 0) OR (octet_length((tagline)::text) > 0)))
);

CREATE TABLE reference_usage_rebuilds (
    site_id uuid NOT NULL,
    after_content_id uuid,
    after_revision bigint DEFAULT 0 NOT NULL,
    CONSTRAINT reference_usage_rebuilds_after_revision_check CHECK ((after_revision >= 0))
);

CREATE TABLE remote_mcp_admission (
    site_id uuid NOT NULL,
    generation bigint NOT NULL,
    enabled boolean NOT NULL,
    config_digest bytea,
    CONSTRAINT remote_mcp_admission_check CHECK (((enabled AND (config_digest IS NOT NULL)) OR ((NOT enabled) AND (config_digest IS NULL)))),
    CONSTRAINT remote_mcp_admission_generation_check CHECK ((generation >= 0))
);

CREATE TABLE remote_mcp_grants (
    site_id uuid NOT NULL,
    config_digest bytea NOT NULL,
    config_generation bigint NOT NULL,
    grant_id uuid NOT NULL,
    actor_id uuid NOT NULL,
    session_digest bytea NOT NULL,
    client_id character varying(128) NOT NULL,
    redirect_uri character varying(1024) NOT NULL,
    resource_uri character varying(1024) NOT NULL,
    challenge character(43) NOT NULL,
    content_id uuid NOT NULL,
    content_version bigint NOT NULL,
    draft_revision bigint NOT NULL,
    share_text boolean NOT NULL,
    share_seo boolean NOT NULL,
    share_media boolean NOT NULL,
    code_digest bytea NOT NULL,
    code_expires_at timestamp with time zone NOT NULL,
    code_consumed boolean NOT NULL,
    token_digest bytea,
    approved_at timestamp with time zone NOT NULL,
    expires_at timestamp with time zone NOT NULL,
    revoked boolean NOT NULL,
    grant_format smallint DEFAULT 1 NOT NULL,
    full_read boolean DEFAULT false NOT NULL,
    save_draft boolean DEFAULT false NOT NULL,
    read_history boolean DEFAULT false NOT NULL,
    CONSTRAINT remote_mcp_grants_check1 CHECK (((code_expires_at > approved_at) AND (expires_at >= code_expires_at))),
    CONSTRAINT remote_mcp_grants_check2 CHECK (((code_consumed AND (token_digest IS NOT NULL)) OR ((NOT code_consumed) AND (token_digest IS NULL)))),
    CONSTRAINT remote_mcp_grants_config_generation_check CHECK ((config_generation > 0)),
    CONSTRAINT remote_mcp_grants_content_version_check CHECK ((content_version > 0)),
    CONSTRAINT remote_mcp_grants_draft_revision_check CHECK ((draft_revision > 0)),
    CONSTRAINT remote_mcp_history_scopes CHECK ((((grant_format = 1) AND (NOT full_read) AND (NOT save_draft) AND (NOT read_history) AND (share_text OR share_seo OR share_media)) OR ((grant_format = 2) AND full_read AND (NOT read_history)) OR ((grant_format = 3) AND full_read AND read_history)))
);

CREATE TABLE remote_mcp_pending (
    site_id uuid NOT NULL,
    config_digest bytea NOT NULL,
    config_generation bigint NOT NULL,
    pending_id uuid NOT NULL,
    browser_digest bytea NOT NULL,
    client_id character varying(128) NOT NULL,
    redirect_uri character varying(1024) NOT NULL,
    resource_uri character varying(1024) NOT NULL,
    challenge character(43) NOT NULL,
    requested_scopes character varying(512) NOT NULL,
    client_state character varying(512),
    created_at timestamp with time zone NOT NULL,
    expires_at timestamp with time zone NOT NULL,
    CONSTRAINT remote_mcp_pending_check CHECK ((expires_at > created_at)),
    CONSTRAINT remote_mcp_pending_config_generation_check CHECK ((config_generation > 0))
);

CREATE TABLE remote_mcp_pending_operations (
    site_id uuid NOT NULL,
    pending_id uuid NOT NULL,
    operation_id character varying(128) NOT NULL COLLATE pg_catalog."C",
    semantic_version integer NOT NULL,
    CONSTRAINT remote_mcp_pending_operations_operation_id_check CHECK (((octet_length((operation_id)::text) >= 1) AND (octet_length((operation_id)::text) <= 128))),
    CONSTRAINT remote_mcp_pending_operations_semantic_version_check CHECK ((semantic_version BETWEEN 1 AND 2147483647))
);

CREATE TABLE remote_mcp_site_grant_operations (
    site_id uuid NOT NULL,
    grant_id uuid NOT NULL,
    operation_id character varying(128) NOT NULL COLLATE pg_catalog."C",
    semantic_version integer NOT NULL,
    CONSTRAINT remote_mcp_site_grant_operations_operation_id_check CHECK (((octet_length((operation_id)::text) >= 1) AND (octet_length((operation_id)::text) <= 128))),
    CONSTRAINT remote_mcp_site_grant_operations_semantic_version_check CHECK ((semantic_version BETWEEN 1 AND 2147483647))
);

CREATE TABLE remote_mcp_site_grants (
    site_id uuid NOT NULL,
    grant_id uuid NOT NULL,
    grant_format smallint DEFAULT 4 NOT NULL,
    config_digest bytea NOT NULL,
    config_generation bigint NOT NULL,
    actor_id uuid NOT NULL,
    session_digest bytea NOT NULL,
    restore_epoch uuid,
    client_id character varying(128) NOT NULL,
    redirect_uri character varying(1024) NOT NULL,
    resource_uri character varying(1024) NOT NULL,
    challenge character(43) NOT NULL,
    requested_scopes character varying(512) NOT NULL,
    code_digest bytea NOT NULL,
    code_expires_at timestamp with time zone NOT NULL,
    code_consumed boolean NOT NULL,
    token_digest bytea,
    approved_at timestamp with time zone NOT NULL,
    expires_at timestamp with time zone NOT NULL,
    revoked boolean NOT NULL,
    CONSTRAINT remote_mcp_site_grants_check CHECK (((code_expires_at > approved_at) AND (expires_at >= code_expires_at))),
    CONSTRAINT remote_mcp_site_grants_check1 CHECK (((code_consumed AND (token_digest IS NOT NULL)) OR ((NOT code_consumed) AND (token_digest IS NULL)))),
    CONSTRAINT remote_mcp_site_grants_code_digest_check CHECK ((octet_length(code_digest) = 32)),
    CONSTRAINT remote_mcp_site_grants_config_digest_check CHECK ((octet_length(config_digest) = 32)),
    CONSTRAINT remote_mcp_site_grants_config_generation_check CHECK ((config_generation > 0)),
    CONSTRAINT remote_mcp_site_grants_grant_format_check CHECK ((grant_format = 4)),
    CONSTRAINT remote_mcp_site_grants_session_digest_check CHECK ((octet_length(session_digest) = 32)),
    CONSTRAINT remote_mcp_site_grants_token_digest_check CHECK (((token_digest IS NULL) OR (octet_length(token_digest) = 32)))
);

CREATE TABLE revision_gallery_images (
    content_id uuid NOT NULL,
    revision bigint NOT NULL,
    site_id uuid NOT NULL,
    version_id uuid NOT NULL,
    field_id uuid NOT NULL
);

CREATE TABLE revision_inline_images (
    content_id uuid NOT NULL,
    revision bigint NOT NULL,
    site_id uuid NOT NULL,
    version_id uuid NOT NULL,
    direct_reference boolean DEFAULT true NOT NULL
);

CREATE TABLE revision_reference_uses (
    site_id uuid NOT NULL,
    target_kind character varying(8) NOT NULL,
    target_id uuid NOT NULL,
    content_id uuid NOT NULL,
    revision bigint NOT NULL,
    ordinal integer NOT NULL,
    occurrence_path character varying(1450) NOT NULL,
    field_key character varying(128) NOT NULL,
    target_revision bigint DEFAULT 0 NOT NULL,
    CONSTRAINT revision_reference_uses_ordinal_check CHECK ((ordinal >= 0)),
    CONSTRAINT revision_reference_uses_target_kind_check CHECK ((target_kind IN ('article', 'media'))),
    CONSTRAINT revision_reference_uses_target_revision_check CHECK ((target_revision >= 0))
);

CREATE TABLE revision_shared_editions (
    content_id uuid NOT NULL,
    revision bigint NOT NULL,
    edition_id uuid NOT NULL,
    CONSTRAINT revision_shared_editions_revision_check CHECK ((revision > 0))
);

CREATE TABLE revision_usage_sets (
    site_id uuid NOT NULL,
    content_id uuid NOT NULL,
    revision bigint NOT NULL,
    occurrence_count integer NOT NULL,
    CONSTRAINT revision_usage_sets_occurrence_count_check CHECK ((occurrence_count > 0))
);

CREATE TABLE routes (
    site_id uuid NOT NULL,
    host_id uuid NOT NULL,
    normalized_path character varying(512) NOT NULL COLLATE pg_catalog."C",
    content_id uuid NOT NULL,
    kind character varying(16) NOT NULL,
    redirect_status smallint DEFAULT 308 NOT NULL,
    CONSTRAINT routes_kind_check CHECK ((kind IN ('canonical', 'redirect'))),
    CONSTRAINT routes_normalized_path_check CHECK ((octet_length((normalized_path)::text) <= 512)),
    CONSTRAINT routes_redirect_status_valid CHECK (((redirect_status = ANY (ARRAY[301, 302, 307, 308])) AND (((kind)::text = 'redirect'::text) OR (redirect_status = 308))))
);

CREATE TABLE schema_gallery_fields (
    type_id uuid NOT NULL,
    schema_version bigint NOT NULL,
    field_id uuid NOT NULL
);

CREATE TABLE schema_versions (
    type_id uuid NOT NULL,
    schema_version bigint NOT NULL,
    definition jsonb NOT NULL,
    field_groups jsonb,
    CONSTRAINT schema_versions_schema_version_check CHECK ((schema_version > 0))
);

CREATE TABLE search_settings (
    site_id uuid NOT NULL,
    host_id uuid NOT NULL,
    version bigint NOT NULL,
    mode character varying(16) NOT NULL COLLATE pg_catalog."C",
    profile_id character varying(64) NOT NULL COLLATE pg_catalog."C",
    CONSTRAINT search_settings_check CHECK (((((mode)::text = 'hybrid'::text) AND ((profile_id)::text ~ '^[a-f0-9]{64}$'::text)) OR ((mode IN ('runtime', 'keyword')) AND ((profile_id)::text = ''::text)))),
    CONSTRAINT search_settings_mode_check CHECK ((mode IN ('runtime', 'keyword', 'hybrid'))),
    CONSTRAINT search_settings_version_check CHECK ((version > 0))
);

CREATE TABLE section_public_approvals (
    site_id uuid NOT NULL,
    content_id uuid NOT NULL,
    revision bigint NOT NULL,
    publisher_id uuid NOT NULL,
    approved_at timestamp with time zone NOT NULL,
    CONSTRAINT section_public_approvals_revision_check CHECK ((revision > 0))
);

CREATE TABLE security_events (
    site_id uuid NOT NULL,
    event_id uuid NOT NULL,
    kind character varying(16) NOT NULL COLLATE pg_catalog."C",
    address character varying(45) NOT NULL COLLATE pg_catalog."C",
    scope character varying(64) NOT NULL COLLATE pg_catalog."C",
    attempts integer NOT NULL,
    first_at timestamp with time zone NOT NULL,
    last_at timestamp with time zone NOT NULL,
    CONSTRAINT security_events_address_check CHECK (((address)::text <> ''::text)),
    CONSTRAINT security_events_attempts_check CHECK ((attempts > 0)),
    CONSTRAINT security_events_check CHECK ((last_at >= first_at)),
    CONSTRAINT security_events_kind_check CHECK ((kind IN ('ip_blocked', 'rate_limited', 'locked_out')))
);

CREATE TABLE security_ip_rules (
    site_id uuid NOT NULL,
    rule_id uuid NOT NULL,
    network character varying(43) NOT NULL COLLATE pg_catalog."C",
    action character varying(5) NOT NULL COLLATE pg_catalog."C",
    note character varying(200) NOT NULL,
    created_at timestamp with time zone NOT NULL,
    created_by uuid,
    expires_at timestamp with time zone,
    CONSTRAINT security_ip_rules_action_check CHECK ((action IN ('allow', 'block'))),
    CONSTRAINT security_ip_rules_network_check CHECK (((network)::text <> ''::text))
);

CREATE TABLE shared_field_editions (
    edition_id uuid NOT NULL,
    site_id uuid NOT NULL,
    translation_group_id uuid NOT NULL,
    type_id uuid NOT NULL,
    schema_version bigint NOT NULL,
    fields jsonb NOT NULL,
    created_at timestamp with time zone NOT NULL,
    CONSTRAINT shared_field_editions_schema_version_check CHECK ((schema_version > 0))
);

CREATE TABLE sign_in_limits (
    site_id uuid NOT NULL,
    bucket bytea NOT NULL,
    attempts integer NOT NULL,
    expires_at timestamp with time zone NOT NULL,
    scope character varying(32) COLLATE pg_catalog."C",
    attempt_limit integer,
    CONSTRAINT sign_in_limits_attempt_limit_check CHECK ((attempt_limit > 0)),
    CONSTRAINT sign_in_limits_attempts_check CHECK ((attempts >= 0)),
    CONSTRAINT sign_in_limits_bucket_check CHECK ((octet_length(bucket) = 32)),
    CONSTRAINT sign_in_limits_scope_check CHECK (((scope)::text <> ''::text))
);

CREATE TABLE site_account_audit (
    site_id uuid NOT NULL,
    audit_id uuid NOT NULL,
    actor_id uuid,
    action character varying(64) NOT NULL COLLATE pg_catalog."C",
    user_id uuid,
    role_id character varying(48) COLLATE pg_catalog."C",
    details jsonb NOT NULL,
    created_at timestamp with time zone NOT NULL,
    CONSTRAINT site_account_audit_action_check CHECK (((action)::text <> ''::text)),
    CONSTRAINT site_account_audit_details_check CHECK (((jsonb_typeof(details) = 'object'::text) AND (octet_length((details)::text) <= 4096)))
);

CREATE TABLE site_api_key_admission (
    site_id uuid NOT NULL,
    kind character varying(16) NOT NULL COLLATE pg_catalog."C",
    event_count bigint NOT NULL,
    dropped_count bigint NOT NULL,
    updated_at timestamp with time zone NOT NULL,
    CONSTRAINT site_api_key_admission_check CHECK (((((kind)::text = 'issuance'::text) AND (event_count = 0) AND (dropped_count = 0)) OR (((kind)::text = 'lifecycle'::text) AND (event_count <= 2000)) OR ((kind)::text = 'request'::text))),
    CONSTRAINT site_api_key_admission_dropped_count_check CHECK ((dropped_count BETWEEN 0 AND '9007199254740991'::bigint)),
    CONSTRAINT site_api_key_admission_event_count_check CHECK ((event_count BETWEEN 0 AND 8000)),
    CONSTRAINT site_api_key_admission_kind_check CHECK ((kind IN ('issuance', 'lifecycle', 'request')))
);

CREATE TABLE site_api_key_events (
    site_id uuid NOT NULL,
    event_id uuid NOT NULL,
    pool character varying(16) NOT NULL COLLATE pg_catalog."C",
    key_id uuid,
    actor_id uuid,
    owner_id uuid,
    operation_id character varying(128) NOT NULL COLLATE pg_catalog."C",
    action character varying(32) NOT NULL COLLATE pg_catalog."C",
    outcome character varying(24) NOT NULL COLLATE pg_catalog."C",
    reason character varying(32) NOT NULL COLLATE pg_catalog."C",
    key_version bigint NOT NULL,
    target_id uuid,
    correlation_id uuid NOT NULL,
    created_at timestamp with time zone NOT NULL,
    CONSTRAINT site_api_key_event_actions CHECK ((action IN ('created', 'rotated', 'reduced', 'revoked', 'retired', 'restore_disarmed', 'owner_erased', 'read_prepared', 'save_committed', 'release_authorized', 'refused', 'operation_prepared', 'operation_committed'))),
    CONSTRAINT site_api_key_events_check CHECK ((((pool)::text <> 'lifecycle'::text) OR ((key_id IS NOT NULL) AND (owner_id IS NOT NULL)))),
    CONSTRAINT site_api_key_events_key_version_check CHECK ((key_version BETWEEN 0 AND '9007199254740991'::bigint)),
    CONSTRAINT site_api_key_events_outcome_check CHECK ((outcome IN ('committed', 'prepared', 'authorized', 'refused', 'unknown'))),
    CONSTRAINT site_api_key_events_pool_check CHECK ((pool IN ('lifecycle', 'request'))),
    CONSTRAINT site_api_key_events_reason_check CHECK ((reason IN ('', 'expired', 'owner_changed', 'restore', 'owner_erased', 'owner_revoked', 'operator_revoked', 'scope', 'credentials', 'conflict', 'unavailable', 'unsupported', 'origin', 'transport', 'ambiguous', 'invalid'))),
    CONSTRAINT site_api_key_exact_event_operations CHECK ((octet_length((operation_id)::text) <= 128))
);

CREATE TABLE site_api_keys (
    site_id uuid NOT NULL,
    key_id uuid NOT NULL,
    owner_id uuid NOT NULL,
    created_by uuid NOT NULL,
    name character varying(80) NOT NULL,
    secret_digest bytea,
    key_version bigint NOT NULL,
    credential_version bigint NOT NULL,
    policy_version integer NOT NULL,
    restore_epoch uuid,
    scope_locale character varying(64),
    created_at timestamp with time zone NOT NULL,
    updated_at timestamp with time zone NOT NULL,
    expires_at timestamp with time zone NOT NULL,
    revoked_at timestamp with time zone,
    revoked_reason character varying(32) NOT NULL COLLATE pg_catalog."C",
    last_used_at timestamp with time zone,
    capabilities bigint DEFAULT 0 NOT NULL,
    CONSTRAINT site_api_keys_capabilities CHECK (((capabilities BETWEEN 0 AND 8191) AND ((revoked_at IS NOT NULL) OR (capabilities > 0)))),
    CONSTRAINT site_api_keys_check CHECK ((created_by = owner_id)),
    CONSTRAINT site_api_keys_check1 CHECK (((updated_at >= created_at) AND (expires_at > created_at))),
    CONSTRAINT site_api_keys_check2 CHECK (((secret_digest IS NULL) = (revoked_at IS NOT NULL))),
    CONSTRAINT site_api_keys_check3 CHECK ((((revoked_at IS NULL) AND ((revoked_reason)::text = ''::text)) OR ((revoked_at >= created_at) AND (revoked_reason IN ('owner_revoked', 'operator_revoked', 'expired', 'owner_changed', 'restore', 'owner_erased'))))),
    CONSTRAINT site_api_keys_check4 CHECK (((last_used_at IS NULL) OR (last_used_at BETWEEN created_at AND expires_at))),
    CONSTRAINT site_api_keys_credential_version_check CHECK ((credential_version > 0)),
    CONSTRAINT site_api_keys_key_version_check CHECK (((key_version > 0) AND (key_version <= '9007199254740991'::bigint))),
    CONSTRAINT site_api_keys_name_check CHECK ((octet_length((name)::text) <= 320)),
    CONSTRAINT site_api_keys_policy_version_check CHECK ((policy_version = 1)),
    CONSTRAINT site_api_keys_scope_locale_check CHECK (((scope_locale IS NULL) OR ((scope_locale)::text <> ''::text))),
    CONSTRAINT site_api_keys_secret_digest_check CHECK (((secret_digest IS NULL) OR (octet_length(secret_digest) = 32)))
);

CREATE TABLE site_general_settings (
    site_id uuid NOT NULL,
    version bigint NOT NULL,
    time_zone character varying(64) NOT NULL COLLATE pg_catalog."C",
    date_format character varying(64) NOT NULL,
    time_format character varying(64) NOT NULL,
    week_start smallint NOT NULL,
    admin_email character varying(254) NOT NULL COLLATE pg_catalog."C",
    CONSTRAINT site_general_settings_version_check CHECK ((version > 0)),
    CONSTRAINT site_general_settings_week_start_check CHECK ((week_start BETWEEN 0 AND 6))
);

CREATE TABLE site_installation (
    singleton integer NOT NULL,
    site_id uuid NOT NULL,
    host_id uuid NOT NULL,
    post_type_id uuid NOT NULL,
    page_type_id uuid NOT NULL,
    CONSTRAINT site_installation_singleton_check CHECK ((singleton = 1))
);

CREATE TABLE site_mail_settings (
    site_id uuid NOT NULL,
    version bigint NOT NULL,
    notification_sender character varying(254) NOT NULL COLLATE pg_catalog."C",
    desk_origin character varying(255) NOT NULL COLLATE pg_catalog."C",
    locale character varying(35) NOT NULL COLLATE pg_catalog."C",
    updated_at timestamp with time zone NOT NULL,
    updated_by uuid,
    CONSTRAINT site_mail_settings_locale_check CHECK (((locale)::text <> ''::text)),
    CONSTRAINT site_mail_settings_version_check CHECK ((version > 0))
);

CREATE TABLE site_option_editions (
    site_id uuid NOT NULL,
    page_key character varying(64) NOT NULL COLLATE pg_catalog."C",
    locale character varying(35) NOT NULL COLLATE pg_catalog."C",
    version bigint NOT NULL,
    fields jsonb NOT NULL,
    CONSTRAINT site_option_editions_version_check CHECK ((version > 0))
);

CREATE TABLE site_option_pages (
    site_id uuid NOT NULL,
    page_key character varying(64) NOT NULL COLLATE pg_catalog."C",
    title character varying(160) NOT NULL,
    version bigint NOT NULL,
    definition jsonb NOT NULL,
    CONSTRAINT site_option_pages_version_check CHECK ((version > 0))
);

CREATE TABLE site_roles (
    site_id uuid NOT NULL,
    role_id character varying(48) NOT NULL COLLATE pg_catalog."C",
    label character varying(128) NOT NULL,
    capabilities smallint NOT NULL,
    version bigint NOT NULL,
    CONSTRAINT site_roles_area_capabilities CHECK ((capabilities BETWEEN 0 AND 8191)),
    CONSTRAINT site_roles_version_check CHECK ((version > 0))
);

CREATE TABLE site_seo_noindex_types (
    site_id uuid NOT NULL,
    type_key character varying(64) NOT NULL COLLATE pg_catalog."C"
);

CREATE TABLE site_seo_settings (
    site_id uuid NOT NULL,
    version bigint NOT NULL,
    definition jsonb NOT NULL,
    CONSTRAINT site_seo_settings_version_check CHECK ((version > 0))
);

CREATE TABLE site_user_devices (
    site_id uuid NOT NULL,
    user_id uuid NOT NULL,
    device_digest bytea NOT NULL,
    first_seen_at timestamp with time zone NOT NULL,
    last_seen_at timestamp with time zone NOT NULL,
    CONSTRAINT site_user_devices_device_digest_check CHECK ((octet_length(device_digest) = 32))
);

CREATE TABLE site_user_grant_changes (
    site_id uuid NOT NULL,
    user_id uuid NOT NULL,
    version bigint NOT NULL,
    actor_id uuid NOT NULL,
    changed_at timestamp(6) with time zone NOT NULL,
    before_role character varying(48) NOT NULL,
    before_locale character varying(64) NOT NULL,
    after_role character varying(48) NOT NULL,
    after_locale character varying(64) NOT NULL,
    CONSTRAINT site_user_grant_changes_version CHECK ((((version = 1) AND ((before_role)::text = ''::text) AND ((before_locale)::text = ''::text)) OR ((version > 1) AND ((before_role)::text <> ''::text))))
);

CREATE TABLE site_user_preferences (
    site_id uuid NOT NULL,
    user_id uuid NOT NULL,
    preference_key character varying(32) NOT NULL COLLATE pg_catalog."C",
    version bigint NOT NULL,
    preferences jsonb NOT NULL,
    CONSTRAINT site_user_preferences_version_check CHECK ((version > 0))
);

CREATE TABLE site_user_recovery (
    site_id uuid NOT NULL,
    user_id uuid NOT NULL,
    email character varying(254) NOT NULL,
    token_digest bytea,
    expires_at timestamp with time zone,
    credential_version bigint,
    mail_id uuid,
    CONSTRAINT site_user_recovery_check CHECK ((((token_digest IS NULL) AND (expires_at IS NULL) AND (credential_version IS NULL) AND (mail_id IS NULL)) OR ((token_digest IS NOT NULL) AND (expires_at IS NOT NULL) AND (credential_version IS NOT NULL) AND (mail_id IS NOT NULL)))),
    CONSTRAINT site_user_recovery_credential_version_check CHECK ((credential_version > 0)),
    CONSTRAINT site_user_recovery_email_check CHECK (((octet_length((email)::text) >= 1) AND (octet_length((email)::text) <= 254))),
    CONSTRAINT site_user_recovery_token_digest_check CHECK ((octet_length(token_digest) = 32))
);

CREATE TABLE site_user_recovery_codes (
    site_id uuid NOT NULL,
    user_id uuid NOT NULL,
    code_digest bytea NOT NULL,
    CONSTRAINT site_user_recovery_codes_code_digest_check CHECK ((octet_length(code_digest) = 32))
);

CREATE TABLE site_user_recovery_confirmations (
    site_id uuid NOT NULL,
    user_id uuid NOT NULL,
    email character varying(254) NOT NULL,
    token_digest bytea NOT NULL,
    credential_version bigint NOT NULL,
    expires_at timestamp with time zone NOT NULL,
    mail_id uuid NOT NULL,
    CONSTRAINT site_user_recovery_confirmations_credential_version_check CHECK ((credential_version > 0)),
    CONSTRAINT site_user_recovery_confirmations_email_check CHECK (((octet_length((email)::text) >= 1) AND (octet_length((email)::text) <= 254))),
    CONSTRAINT site_user_recovery_confirmations_token_digest_check CHECK ((octet_length(token_digest) = 32))
);

CREATE TABLE site_user_totp (
    site_id uuid NOT NULL,
    user_id uuid NOT NULL,
    sealed_seed bytea NOT NULL,
    last_counter bigint NOT NULL,
    CONSTRAINT site_user_totp_last_counter_check CHECK ((last_counter >= 0)),
    CONSTRAINT site_user_totp_sealed_seed_check CHECK (((octet_length(sealed_seed) >= 1) AND (octet_length(sealed_seed) <= 512)))
);

CREATE TABLE site_users (
    site_id uuid NOT NULL,
    user_id uuid NOT NULL,
    username character varying(64) COLLATE pg_catalog."C",
    password_verifier character varying(128) NOT NULL,
    credential_version bigint DEFAULT 1 NOT NULL,
    role character varying(16) COLLATE pg_catalog."C",
    locale character varying(64) NOT NULL COLLATE pg_catalog."C",
    custom_role character varying(48) COLLATE pg_catalog."C",
    erased_at timestamp(6) with time zone,
    CONSTRAINT site_users_credential_version_check CHECK ((credential_version > 0)),
    CONSTRAINT site_users_erasure_state CHECK ((((erased_at IS NULL) AND (username IS NOT NULL) AND ((username)::text <> ''::text) AND ((password_verifier)::text <> ''::text) AND ((role IS NULL) <> (custom_role IS NULL))) OR ((erased_at IS NOT NULL) AND (username IS NULL) AND ((password_verifier)::text = ''::text) AND (role IS NULL) AND (custom_role IS NULL) AND ((locale)::text = ''::text)))),
    CONSTRAINT site_users_role_check CHECK ((role IN ('admin', 'editor', 'translator', 'publisher')))
);

CREATE TABLE storage_upgrades (
    upgrade_key character varying(64) NOT NULL,
    completed_at timestamp(6) with time zone
);

CREATE TABLE taxonomy_field_editions (
    site_id uuid NOT NULL,
    kind character varying(16) NOT NULL COLLATE pg_catalog."C",
    group_key character varying(64) NOT NULL COLLATE pg_catalog."C",
    term_id uuid NOT NULL,
    locale character varying(35) NOT NULL COLLATE pg_catalog."C",
    version bigint NOT NULL,
    fields jsonb NOT NULL,
    CONSTRAINT taxonomy_field_editions_kind_check CHECK ((kind IN ('category', 'tag'))),
    CONSTRAINT taxonomy_field_editions_version_check CHECK ((version > 0))
);

CREATE TABLE taxonomy_field_groups (
    site_id uuid NOT NULL,
    kind character varying(16) NOT NULL COLLATE pg_catalog."C",
    group_key character varying(64) NOT NULL COLLATE pg_catalog."C",
    title character varying(160) NOT NULL,
    version bigint NOT NULL,
    definition jsonb NOT NULL,
    CONSTRAINT taxonomy_field_groups_kind_check CHECK ((kind IN ('category', 'tag'))),
    CONSTRAINT taxonomy_field_groups_version_check CHECK ((version > 0))
);

CREATE TABLE taxonomy_localizations (
    site_id uuid NOT NULL,
    term_id uuid NOT NULL,
    kind character varying(16) NOT NULL COLLATE pg_catalog."C",
    locale character varying(35) NOT NULL COLLATE pg_catalog."C",
    label character varying(255) NOT NULL,
    normalized_slug character varying(512) NOT NULL COLLATE pg_catalog."C",
    description character varying(4000) DEFAULT ''::character varying NOT NULL
);

CREATE TABLE taxonomy_slug_claims (
    site_id uuid NOT NULL,
    locale character varying(35) NOT NULL COLLATE pg_catalog."C",
    kind character varying(16) NOT NULL COLLATE pg_catalog."C",
    normalized_slug character varying(512) NOT NULL COLLATE pg_catalog."C",
    term_id uuid NOT NULL
);

CREATE TABLE taxonomy_terms (
    site_id uuid NOT NULL,
    term_id uuid NOT NULL,
    kind character varying(16) NOT NULL COLLATE pg_catalog."C",
    parent_id uuid,
    CONSTRAINT taxonomy_terms_kind_check CHECK ((kind IN ('category', 'tag')))
);

CREATE TABLE term_assignments (
    site_id uuid NOT NULL,
    content_id uuid NOT NULL,
    revision bigint NOT NULL,
    term_id uuid NOT NULL,
    CONSTRAINT term_assignments_revision_check CHECK ((revision > 0))
);

CREATE TABLE theme_activations (
    site_id uuid NOT NULL,
    generation bigint NOT NULL,
    theme_id character varying(128) NOT NULL COLLATE pg_catalog."C",
    theme_version character varying(128) NOT NULL COLLATE pg_catalog."C",
    release_digest character varying(64) NOT NULL COLLATE pg_catalog."C",
    actor_id uuid,
    activated_at timestamp with time zone,
    CONSTRAINT theme_activations_generation_check CHECK ((generation > 0))
);

CREATE TABLE translation_groups (
    translation_group_id uuid NOT NULL,
    site_id uuid NOT NULL,
    type_id uuid NOT NULL,
    source_content_id uuid
);

CREATE TABLE type_provision_steps (
    type_id uuid NOT NULL,
    step_name character varying(64) NOT NULL COLLATE pg_catalog."C",
    checksum character varying(64) NOT NULL COLLATE pg_catalog."C",
    completed_at timestamp(6) with time zone
);

CREATE TABLE type_schema_updates (
    type_id uuid NOT NULL,
    base_version bigint NOT NULL,
    target_version bigint NOT NULL,
    phase character varying(16) NOT NULL,
    cursor_content_id uuid,
    CONSTRAINT type_schema_updates_check CHECK ((target_version = (base_version + 1))),
    CONSTRAINT type_schema_updates_phase_check CHECK ((phase IN ('build', 'cleanup')))
);

CREATE TABLE user_field_editions (
    site_id uuid NOT NULL,
    user_id uuid NOT NULL,
    group_key character varying(64) NOT NULL COLLATE pg_catalog."C",
    version bigint NOT NULL,
    fields jsonb NOT NULL,
    CONSTRAINT user_field_editions_version_check CHECK ((version > 0))
);

CREATE TABLE user_field_groups (
    site_id uuid NOT NULL,
    group_key character varying(64) NOT NULL COLLATE pg_catalog."C",
    title character varying(160) NOT NULL,
    version bigint NOT NULL,
    definition jsonb NOT NULL,
    CONSTRAINT user_field_groups_version_check CHECK ((version > 0))
);

CREATE TABLE user_sessions (
    site_id uuid NOT NULL,
    user_id uuid NOT NULL,
    token_digest bytea NOT NULL,
    credential_version bigint NOT NULL,
    expires_at timestamp with time zone NOT NULL,
    CONSTRAINT user_sessions_credential_version_check CHECK ((credential_version > 0)),
    CONSTRAINT user_sessions_token_digest_check CHECK ((octet_length(token_digest) = 32))
);

CREATE TABLE wordpress_event_feed_identities (
    site_id uuid NOT NULL,
    host_id uuid NOT NULL,
    content_id uuid NOT NULL,
    rss_guid text NOT NULL COLLATE pg_catalog."C",
    rss_permalink boolean NOT NULL,
    atom_id text NOT NULL COLLATE pg_catalog."C",
    CONSTRAINT wordpress_event_feed_identities_rss_permalink_check CHECK ((rss_permalink = ANY (ARRAY[true, false])))
);

CREATE TABLE wordpress_event_feed_imports (
    site_id uuid NOT NULL,
    host_id uuid NOT NULL,
    type_id uuid NOT NULL,
    source_key character varying(128) NOT NULL COLLATE pg_catalog."C",
    atom_feed_id text NOT NULL COLLATE pg_catalog."C",
    field_map jsonb NOT NULL
);

CREATE TABLE wordpress_feed_identities (
    site_id uuid NOT NULL,
    host_id uuid NOT NULL,
    content_id uuid NOT NULL,
    rss_guid text NOT NULL COLLATE pg_catalog."C",
    rss_permalink boolean NOT NULL,
    atom_id text NOT NULL COLLATE pg_catalog."C",
    CONSTRAINT wordpress_feed_identities_atom_id_check CHECK (((octet_length(atom_id) >= 1) AND (octet_length(atom_id) <= 2048))),
    CONSTRAINT wordpress_feed_identities_rss_guid_check CHECK (((octet_length(rss_guid) >= 1) AND (octet_length(rss_guid) <= 2048)))
);

CREATE TABLE wordpress_feed_imports (
    site_id uuid NOT NULL,
    host_id uuid NOT NULL,
    type_id uuid NOT NULL,
    source_key character varying(128) NOT NULL COLLATE pg_catalog."C",
    atom_feed_id text NOT NULL COLLATE pg_catalog."C",
    CONSTRAINT wordpress_feed_imports_atom_feed_id_check CHECK (((octet_length(atom_feed_id) >= 1) AND (octet_length(atom_feed_id) <= 2048)))
);

CREATE TABLE wordpress_import_items (
    site_id uuid NOT NULL,
    source_key character varying(128) NOT NULL COLLATE pg_catalog."C",
    external_id bigint NOT NULL,
    group_key character varying(128) NOT NULL COLLATE pg_catalog."C",
    content_id uuid NOT NULL,
    fingerprint bytea NOT NULL,
    draft_revision bigint NOT NULL,
    content_version bigint NOT NULL,
    seo_provider character varying(9) DEFAULT ''::character varying NOT NULL,
    convert_lists boolean DEFAULT false NOT NULL,
    list_revision bigint,
    seo_focus_version bigint,
    CONSTRAINT wordpress_import_items_content_version_check CHECK ((content_version > 0)),
    CONSTRAINT wordpress_import_items_draft_revision_check CHECK ((draft_revision > 0)),
    CONSTRAINT wordpress_import_items_external_id_check CHECK ((external_id > 0)),
    CONSTRAINT wordpress_import_items_fingerprint_check CHECK ((octet_length(fingerprint) = 32)),
    CONSTRAINT wordpress_import_items_seo_focus_version_check CHECK ((seo_focus_version > 0))
);

CREATE TABLE wordpress_revision_attribution (
    content_id uuid NOT NULL,
    revision bigint NOT NULL,
    author_id uuid,
    source_published_at timestamp(6) with time zone,
    CONSTRAINT wordpress_revision_attribution_check CHECK (((author_id IS NOT NULL) OR (source_published_at IS NOT NULL)))
);

ALTER TABLE ONLY analytics_article_days
    ADD CONSTRAINT analytics_article_days_pkey PRIMARY KEY (site_id, utc_day, host_id, content_id);

ALTER TABLE ONLY analytics_article_days
    ADD CONSTRAINT analytics_article_days_site_id_content_id_utc_day_host_id_key UNIQUE (site_id, content_id, utc_day, host_id);

ALTER TABLE ONLY analytics_days
    ADD CONSTRAINT analytics_days_pkey PRIMARY KEY (site_id, utc_day, host_id);

ALTER TABLE ONLY analytics_listing_days
    ADD CONSTRAINT analytics_listing_days_pkey PRIMARY KEY (site_id, utc_day, host_id, listing_kind, listing_ref, locale);

ALTER TABLE ONLY analytics_referrer_days
    ADD CONSTRAINT analytics_referrer_days_pkey PRIMARY KEY (site_id, utc_day, host_id, referrer_host);

ALTER TABLE ONLY analytics_search_days
    ADD CONSTRAINT analytics_search_days_pkey PRIMARY KEY (site_id, utc_day, host_id, locale, term);

ALTER TABLE ONLY analytics_settings
    ADD CONSTRAINT analytics_settings_pkey PRIMARY KEY (site_id);

ALTER TABLE ONLY article_password_policies
    ADD CONSTRAINT article_password_policies_pkey PRIMARY KEY (site_id, content_id);

ALTER TABLE ONLY article_quality_policies
    ADD CONSTRAINT article_quality_policies_pkey PRIMARY KEY (site_id, content_id);

ALTER TABLE ONLY article_redirect_removals
    ADD CONSTRAINT article_redirect_removals_pkey PRIMARY KEY (site_id, host_id, normalized_path);

ALTER TABLE ONLY article_revisions
    ADD CONSTRAINT article_revisions_pkey PRIMARY KEY (content_id, revision);

ALTER TABLE ONLY article_seo_focus
    ADD CONSTRAINT article_seo_focus_pkey PRIMARY KEY (site_id, content_id);

ALTER TABLE ONLY audit_entries
    ADD CONSTRAINT audit_entries_pkey PRIMARY KEY (audit_id);

ALTER TABLE ONLY block_patterns
    ADD CONSTRAINT block_patterns_pkey PRIMARY KEY (site_id, pattern_id);

ALTER TABLE ONLY consent_policies
    ADD CONSTRAINT consent_policies_pkey PRIMARY KEY (site_id, epoch, policy_version);

ALTER TABLE ONLY consent_receipts
    ADD CONSTRAINT consent_receipts_pkey PRIMARY KEY (site_id, epoch, event_id);

ALTER TABLE ONLY consent_receipts
    ADD CONSTRAINT consent_receipts_site_id_receipt_id_key UNIQUE (site_id, receipt_id);

ALTER TABLE ONLY consent_settings
    ADD CONSTRAINT consent_settings_pkey PRIMARY KEY (site_id);

ALTER TABLE ONLY content_items
    ADD CONSTRAINT content_items_content_id_site_id_key UNIQUE (content_id, site_id);

ALTER TABLE ONLY content_items
    ADD CONSTRAINT content_items_content_id_site_id_type_id_locale_key UNIQUE (content_id, site_id, type_id, locale);

ALTER TABLE ONLY content_items
    ADD CONSTRAINT content_items_content_id_type_id_key UNIQUE (content_id, type_id);

ALTER TABLE ONLY content_items
    ADD CONSTRAINT content_items_pkey PRIMARY KEY (content_id);

ALTER TABLE ONLY content_items
    ADD CONSTRAINT content_items_site_id_translation_group_id_locale_key UNIQUE (site_id, translation_group_id, locale);

ALTER TABLE ONLY content_promotion_links
    ADD CONSTRAINT content_promotion_links_pkey PRIMARY KEY (site_id, source_kind, source_site_id, source_content_id);

ALTER TABLE ONLY content_promotion_links
    ADD CONSTRAINT content_promotion_links_site_id_target_content_id_key UNIQUE (site_id, target_content_id);

ALTER TABLE ONLY content_promotion_receipts
    ADD CONSTRAINT content_promotion_receipts_pkey PRIMARY KEY (site_id, request_id);

ALTER TABLE ONLY content_purges
    ADD CONSTRAINT content_purge_repository_identity UNIQUE (site_id, source_kind, source_id, source_content_id);

ALTER TABLE ONLY content_purges
    ADD CONSTRAINT content_purges_pkey PRIMARY KEY (site_id, content_id);

ALTER TABLE ONLY content_quality_findings
    ADD CONSTRAINT content_quality_findings_pkey PRIMARY KEY (site_id, finding_id);

ALTER TABLE ONLY content_quality_findings
    ADD CONSTRAINT content_quality_findings_site_id_content_id_rule_occurrence_key UNIQUE (site_id, content_id, rule, occurrence);

ALTER TABLE ONLY content_quality_pending
    ADD CONSTRAINT content_quality_pending_pkey PRIMARY KEY (site_id, content_id);

ALTER TABLE ONLY content_search_documents
    ADD CONSTRAINT content_search_documents_pkey PRIMARY KEY (content_id, scope);

ALTER TABLE ONLY content_search_terms
    ADD CONSTRAINT content_search_terms_pkey PRIMARY KEY (content_id, scope, term);

ALTER TABLE ONLY content_syndication_keys
    ADD CONSTRAINT content_syndication_keys_pkey PRIMARY KEY (site_id);

ALTER TABLE ONLY content_syndication_subscriptions
    ADD CONSTRAINT content_syndication_subscriptions_pkey PRIMARY KEY (site_id, content_id);

ALTER TABLE ONLY content_syndication_updates
    ADD CONSTRAINT content_syndication_updates_pkey PRIMARY KEY (site_id, content_id, source_generation);

ALTER TABLE ONLY content_type_archive_redirects
    ADD CONSTRAINT content_type_archive_redirects_pkey PRIMARY KEY (site_id, slug);

ALTER TABLE ONLY content_type_archives
    ADD CONSTRAINT content_type_archives_pkey PRIMARY KEY (site_id, type_id);

ALTER TABLE ONLY content_type_archives
    ADD CONSTRAINT content_type_archives_site_id_slug_key UNIQUE (site_id, slug);

ALTER TABLE ONLY content_type_settings
    ADD CONSTRAINT content_type_settings_pkey PRIMARY KEY (site_id, type_id);

ALTER TABLE ONLY content_types
    ADD CONSTRAINT content_types_pkey PRIMARY KEY (type_id);

ALTER TABLE ONLY content_types
    ADD CONSTRAINT content_types_site_id_namespace_api_key_key UNIQUE (site_id, namespace, api_key);

ALTER TABLE ONLY content_types
    ADD CONSTRAINT content_types_type_id_site_id_key UNIQUE (type_id, site_id);

ALTER TABLE ONLY dependency_generations
    ADD CONSTRAINT dependency_generations_pkey PRIMARY KEY (site_id, scope, scope_key);

ALTER TABLE ONLY discussion_comments
    ADD CONSTRAINT discussion_comments_pkey PRIMARY KEY (site_id, content_id, comment_id);

ALTER TABLE ONLY discussion_comments
    ADD CONSTRAINT discussion_comments_site_id_source_key_source_comment_id_key UNIQUE (site_id, source_key, source_comment_id);

ALTER TABLE ONLY discussion_moderation_audit
    ADD CONSTRAINT discussion_moderation_audit_pkey PRIMARY KEY (site_id, content_id, comment_id, version);

ALTER TABLE ONLY discussion_policies
    ADD CONSTRAINT discussion_policies_pkey PRIMARY KEY (site_id, content_id);

ALTER TABLE ONLY discussion_policy_audit
    ADD CONSTRAINT discussion_policy_audit_pkey PRIMARY KEY (site_id, content_id, version);

ALTER TABLE ONLY discussion_submission_limits
    ADD CONSTRAINT discussion_submission_limits_pkey PRIMARY KEY (site_id);

ALTER TABLE ONLY discussion_submission_receipts
    ADD CONSTRAINT discussion_submission_receipt_site_id_content_id_comment_id_key UNIQUE (site_id, content_id, comment_id);

ALTER TABLE ONLY discussion_submission_receipts
    ADD CONSTRAINT discussion_submission_receipt_site_id_content_id_payload_ha_key UNIQUE (site_id, content_id, payload_hash);

ALTER TABLE ONLY discussion_submission_receipts
    ADD CONSTRAINT discussion_submission_receipts_pkey PRIMARY KEY (site_id, request_id);

ALTER TABLE ONLY documentation_import_editions
    ADD CONSTRAINT documentation_import_editions_pkey PRIMARY KEY (site_id, software_release, topic_id, locale);

ALTER TABLE ONLY documentation_import_editions
    ADD CONSTRAINT documentation_import_editions_site_id_content_id_key UNIQUE (site_id, content_id);

ALTER TABLE ONLY documentation_import_receipts
    ADD CONSTRAINT documentation_import_receipts_pkey PRIMARY KEY (site_id, request_id);

ALTER TABLE ONLY documentation_import_releases
    ADD CONSTRAINT documentation_import_releases_pkey PRIMARY KEY (site_id, software_release);

ALTER TABLE ONLY download_account_usage
    ADD CONSTRAINT download_account_usage_pkey PRIMARY KEY (site_id, package_id, account_id);

ALTER TABLE ONLY download_audit
    ADD CONSTRAINT download_audit_pkey PRIMARY KEY (site_id, audit_id);

ALTER TABLE ONLY download_grants
    ADD CONSTRAINT download_grants_pkey PRIMARY KEY (site_id, grant_id);

ALTER TABLE ONLY download_grants
    ADD CONSTRAINT download_grants_site_id_package_id_request_digest_key UNIQUE (site_id, package_id, request_digest);

ALTER TABLE ONLY download_package_files
    ADD CONSTRAINT download_package_files_pkey PRIMARY KEY (site_id, package_id, version_id);

ALTER TABLE ONLY download_package_passwords
    ADD CONSTRAINT download_package_passwords_pkey PRIMARY KEY (site_id, package_id);

ALTER TABLE ONLY download_package_terms
    ADD CONSTRAINT download_package_terms_pkey PRIMARY KEY (site_id, package_id, version);

ALTER TABLE ONLY download_packages
    ADD CONSTRAINT download_packages_pkey PRIMARY KEY (site_id, package_id);

ALTER TABLE ONLY download_terms_acceptances
    ADD CONSTRAINT download_terms_acceptances_pkey PRIMARY KEY (site_id, package_id, version, grant_id);

ALTER TABLE ONLY editorial_campaign_members
    ADD CONSTRAINT editorial_campaign_members_pkey PRIMARY KEY (site_id, campaign_id, content_id);

ALTER TABLE ONLY editorial_campaigns
    ADD CONSTRAINT editorial_campaigns_pkey PRIMARY KEY (site_id, campaign_id);

ALTER TABLE ONLY editorial_mcp_connections
    ADD CONSTRAINT editorial_mcp_connections_connection_id_key UNIQUE (connection_id);

ALTER TABLE ONLY editorial_mcp_connections
    ADD CONSTRAINT editorial_mcp_connections_pkey PRIMARY KEY (site_id, actor_id, content_id);

ALTER TABLE ONLY editorial_mcp_connections
    ADD CONSTRAINT editorial_mcp_connections_site_id_token_digest_key UNIQUE (site_id, token_digest);

ALTER TABLE ONLY editorial_review_comments
    ADD CONSTRAINT editorial_review_comments_pkey PRIMARY KEY (comment_id);

ALTER TABLE ONLY editorial_review_comments
    ADD CONSTRAINT editorial_review_comments_site_id_request_id_key UNIQUE (site_id, request_id);

ALTER TABLE ONLY editorial_reviews
    ADD CONSTRAINT editorial_reviews_pkey PRIMARY KEY (review_id);

ALTER TABLE ONLY editorial_reviews
    ADD CONSTRAINT editorial_reviews_site_id_content_id_revision_key UNIQUE (site_id, content_id, revision);

ALTER TABLE ONLY editorial_writing_guides
    ADD CONSTRAINT editorial_writing_guides_pkey PRIMARY KEY (site_id, locale);

ALTER TABLE ONLY federated_attempts
    ADD CONSTRAINT federated_attempts_pkey PRIMARY KEY (site_id, attempt_digest);

ALTER TABLE ONLY federated_identities
    ADD CONSTRAINT federated_identities_pkey PRIMARY KEY (site_id, identity_digest);

ALTER TABLE ONLY federated_identities
    ADD CONSTRAINT federated_identities_site_id_user_id_key UNIQUE (site_id, user_id);

ALTER TABLE ONLY form_notification_actions
    ADD CONSTRAINT form_notification_actions_pkey PRIMARY KEY (site_id, action_key, version);

ALTER TABLE ONLY form_submissions
    ADD CONSTRAINT form_submissions_pkey PRIMARY KEY (site_id, form_key, submission_id);

ALTER TABLE ONLY form_submissions
    ADD CONSTRAINT form_submissions_promoted_content_id_key UNIQUE (promoted_content_id);

ALTER TABLE ONLY hybrid_type_upgrades
    ADD CONSTRAINT hybrid_type_upgrades_pkey PRIMARY KEY (type_id);

ALTER TABLE ONLY image_description_terms
    ADD CONSTRAINT image_description_terms_pkey PRIMARY KEY (site_id, version_id, term);

ALTER TABLE ONLY image_descriptions
    ADD CONSTRAINT image_descriptions_pkey PRIMARY KEY (site_id, version_id);

ALTER TABLE ONLY image_job_daily_limits
    ADD CONSTRAINT image_job_daily_limits_pkey PRIMARY KEY (site_id);

ALTER TABLE ONLY image_jobs
    ADD CONSTRAINT image_jobs_pkey PRIMARY KEY (site_id, job_id);

ALTER TABLE ONLY import_jobs
    ADD CONSTRAINT import_jobs_pkey PRIMARY KEY (site_id, job_id);

ALTER TABLE ONLY mail_attempts
    ADD CONSTRAINT mail_attempts_pkey PRIMARY KEY (site_id, mail_id, attempt);

ALTER TABLE ONLY mail_failure_alerts
    ADD CONSTRAINT mail_failure_alerts_pkey PRIMARY KEY (site_id, mail_id, mail_attempt);

ALTER TABLE ONLY mail_failure_alerts
    ADD CONSTRAINT mail_failure_alerts_site_id_event_id_key UNIQUE (site_id, event_id);

ALTER TABLE ONLY mail_intents
    ADD CONSTRAINT mail_intents_pkey PRIMARY KEY (site_id, mail_id);

ALTER TABLE ONLY mail_intents
    ADD CONSTRAINT mail_intents_site_id_key_digest_key UNIQUE (site_id, key_digest);

ALTER TABLE ONLY mail_reconciliations
    ADD CONSTRAINT mail_reconciliations_pkey PRIMARY KEY (site_id, mail_id, decision_id);

ALTER TABLE ONLY mail_routes
    ADD CONSTRAINT mail_routes_pkey PRIMARY KEY (site_id);

ALTER TABLE ONLY mail_templates
    ADD CONSTRAINT mail_templates_pkey PRIMARY KEY (site_id, notification, locale);

ALTER TABLE ONLY mail_worker_reports
    ADD CONSTRAINT mail_worker_reports_pkey PRIMARY KEY (site_id, worker_id);

ALTER TABLE ONLY measurement_settings
    ADD CONSTRAINT measurement_settings_pkey PRIMARY KEY (site_id);

ALTER TABLE ONLY media_rights
    ADD CONSTRAINT media_rights_pkey PRIMARY KEY (site_id, version_id, territory, rights_revision);

ALTER TABLE ONLY media_texts
    ADD CONSTRAINT media_texts_pkey PRIMARY KEY (site_id, version_id, locale);

ALTER TABLE ONLY module_projections
    ADD CONSTRAINT module_projections_pkey PRIMARY KEY (site_id, consumer, content_id, projection_version);

ALTER TABLE ONLY module_states
    ADD CONSTRAINT module_states_pkey PRIMARY KEY (module_id);

ALTER TABLE ONLY navigation_locations
    ADD CONSTRAINT navigation_locations_pkey PRIMARY KEY (site_id, locale, location);

ALTER TABLE ONLY navigation_menu_audit
    ADD CONSTRAINT navigation_menu_audit_pkey PRIMARY KEY (site_id, locale, menu_key, version);

ALTER TABLE ONLY navigation_menu_targets
    ADD CONSTRAINT navigation_menu_targets_pkey PRIMARY KEY (site_id, content_id, locale, menu_key);

ALTER TABLE ONLY navigation_menu_targets
    ADD CONSTRAINT navigation_menu_targets_site_id_locale_menu_key_content_id_key UNIQUE (site_id, locale, menu_key, content_id);

ALTER TABLE ONLY navigation_menu_term_targets
    ADD CONSTRAINT navigation_menu_term_targets_pkey PRIMARY KEY (site_id, term_id, locale, menu_key);

ALTER TABLE ONLY navigation_menu_term_targets
    ADD CONSTRAINT navigation_menu_term_targets_site_id_locale_menu_key_term_i_key UNIQUE (site_id, locale, menu_key, term_id);

ALTER TABLE ONLY navigation_menus
    ADD CONSTRAINT navigation_menus_pkey PRIMARY KEY (site_id, locale, menu_key);

ALTER TABLE ONLY network_directory
    ADD CONSTRAINT network_directory_pkey PRIMARY KEY (primary_site_id);

ALTER TABLE ONLY network_provisions
    ADD CONSTRAINT network_provisions_pkey PRIMARY KEY (primary_site_id, provision_key);

ALTER TABLE ONLY network_provisions
    ADD CONSTRAINT network_provisions_primary_site_id_destination_fingerprint_key UNIQUE (primary_site_id, destination_fingerprint);

ALTER TABLE ONLY network_provisions
    ADD CONSTRAINT network_provisions_primary_site_id_site_id_key UNIQUE (primary_site_id, site_id);

ALTER TABLE ONLY network_site_origins
    ADD CONSTRAINT network_site_origins_pkey PRIMARY KEY (origin);

ALTER TABLE ONLY network_site_origins
    ADD CONSTRAINT network_site_origins_primary_site_id_site_id_origin_role_key UNIQUE (primary_site_id, site_id, origin_role);

ALTER TABLE ONLY network_sites
    ADD CONSTRAINT network_sites_pkey PRIMARY KEY (primary_site_id, site_id);

ALTER TABLE ONLY network_sites
    ADD CONSTRAINT network_sites_primary_site_id_host_id_key UNIQUE (primary_site_id, host_id);

ALTER TABLE ONLY news_publication_dates
    ADD CONSTRAINT news_publication_date_idx UNIQUE (site_id, first_public_at, content_id);

ALTER TABLE ONLY news_publication_dates
    ADD CONSTRAINT news_publication_dates_pkey PRIMARY KEY (site_id, content_id);

ALTER TABLE ONLY not_found_days
    ADD CONSTRAINT not_found_days_pkey PRIMARY KEY (site_id, utc_day, host_id);

ALTER TABLE ONLY not_found_hits
    ADD CONSTRAINT not_found_hits_pkey PRIMARY KEY (site_id, host_id, utc_day, normalized_path);

ALTER TABLE ONLY outbox_deliveries
    ADD CONSTRAINT outbox_deliveries_pkey PRIMARY KEY (site_id, consumer, event_id);

ALTER TABLE ONLY outbox
    ADD CONSTRAINT outbox_pkey PRIMARY KEY (event_id);

ALTER TABLE ONLY pattern_redirect_withdrawals
    ADD CONSTRAINT pattern_redirect_withdrawals_pkey PRIMARY KEY (site_id, host_id, normalized_path);

ALTER TABLE ONLY pattern_redirects
    ADD CONSTRAINT pattern_redirects_pkey PRIMARY KEY (site_id, host_id, source_prefix);

ALTER TABLE ONLY postmark_event_sources
    ADD CONSTRAINT postmark_event_sources_pkey PRIMARY KEY (site_id);

ALTER TABLE ONLY postmark_event_traces
    ADD CONSTRAINT postmark_event_traces_pkey PRIMARY KEY (site_id, generation, trace_digest);

ALTER TABLE ONLY postmark_events
    ADD CONSTRAINT postmark_events_pkey PRIMARY KEY (site_id, event_id);

ALTER TABLE ONLY postmark_events
    ADD CONSTRAINT postmark_events_site_id_generation_semantic_key_key UNIQUE (site_id, generation, semantic_key);

ALTER TABLE ONLY pressprout_restore_state
    ADD CONSTRAINT pressprout_restore_state_pkey PRIMARY KEY (singleton);

ALTER TABLE ONLY preview_grants
    ADD CONSTRAINT preview_grants_pkey PRIMARY KEY (site_id, session_digest, token_digest);

ALTER TABLE ONLY preview_grants
    ADD CONSTRAINT preview_grants_site_id_preview_id_key UNIQUE (site_id, preview_id);

ALTER TABLE ONLY preview_grants
    ADD CONSTRAINT preview_grants_site_id_token_digest_key UNIQUE (site_id, token_digest);

ALTER TABLE ONLY private_blob_releases
    ADD CONSTRAINT private_blob_releases_pkey PRIMARY KEY (checksum);

ALTER TABLE ONLY private_file_versions
    ADD CONSTRAINT private_file_versions_pkey PRIMARY KEY (site_id, version_id);

ALTER TABLE ONLY public_featured_media
    ADD CONSTRAINT public_featured_media_pkey PRIMARY KEY (site_id, version_id);

ALTER TABLE ONLY public_forms
    ADD CONSTRAINT public_forms_pkey PRIMARY KEY (site_id, form_key);

ALTER TABLE ONLY public_inline_media
    ADD CONSTRAINT public_inline_media_pkey PRIMARY KEY (site_id, version_id);

ALTER TABLE ONLY publication_event_journal
    ADD CONSTRAINT publication_event_journal_pkey PRIMARY KEY (site_id, event_id);

ALTER TABLE ONLY publication_schedules
    ADD CONSTRAINT publication_schedules_pkey PRIMARY KEY (schedule_id);

ALTER TABLE ONLY publication_schedules
    ADD CONSTRAINT publication_schedules_site_id_content_id_key UNIQUE (site_id, content_id);

ALTER TABLE ONLY published_field_values
    ADD CONSTRAINT published_field_values_pkey PRIMARY KEY (content_id, value_id);

ALTER TABLE ONLY published_items
    ADD CONSTRAINT published_items_generation_key UNIQUE (content_id, type_id, revision, publication_generation);

ALTER TABLE ONLY published_items
    ADD CONSTRAINT published_items_pkey PRIMARY KEY (content_id);

ALTER TABLE ONLY reading_posts_pages
    ADD CONSTRAINT reading_posts_pages_pkey PRIMARY KEY (site_id, host_id, locale);

ALTER TABLE ONLY reading_settings
    ADD CONSTRAINT reading_settings_pkey PRIMARY KEY (site_id, host_id);

ALTER TABLE ONLY reading_site_profiles
    ADD CONSTRAINT reading_site_profiles_pkey PRIMARY KEY (site_id, host_id, locale);

ALTER TABLE ONLY reference_usage_rebuilds
    ADD CONSTRAINT reference_usage_rebuilds_pkey PRIMARY KEY (site_id);

ALTER TABLE ONLY remote_mcp_admission
    ADD CONSTRAINT remote_mcp_admission_pkey PRIMARY KEY (site_id);

ALTER TABLE ONLY remote_mcp_grants
    ADD CONSTRAINT remote_mcp_grants_pkey PRIMARY KEY (site_id, grant_id);

ALTER TABLE ONLY remote_mcp_pending_operations
    ADD CONSTRAINT remote_mcp_pending_operations_pkey PRIMARY KEY (site_id, pending_id, operation_id);

ALTER TABLE ONLY remote_mcp_pending
    ADD CONSTRAINT remote_mcp_pending_pkey PRIMARY KEY (site_id, pending_id);

ALTER TABLE ONLY remote_mcp_site_grant_operations
    ADD CONSTRAINT remote_mcp_site_grant_operations_pkey PRIMARY KEY (site_id, grant_id, operation_id);

ALTER TABLE ONLY remote_mcp_site_grants
    ADD CONSTRAINT remote_mcp_site_grants_pkey PRIMARY KEY (site_id, grant_id);

ALTER TABLE ONLY remote_mcp_site_grants
    ADD CONSTRAINT remote_mcp_site_grants_site_id_code_digest_key UNIQUE (site_id, code_digest);

ALTER TABLE ONLY remote_mcp_site_grants
    ADD CONSTRAINT remote_mcp_site_grants_site_id_token_digest_key UNIQUE (site_id, token_digest);

ALTER TABLE ONLY revision_gallery_images
    ADD CONSTRAINT revision_gallery_images_pkey PRIMARY KEY (content_id, revision, version_id, field_id);

ALTER TABLE ONLY revision_inline_images
    ADD CONSTRAINT revision_inline_images_pkey PRIMARY KEY (content_id, revision, version_id);

ALTER TABLE ONLY revision_reference_uses
    ADD CONSTRAINT revision_reference_uses_pkey PRIMARY KEY (site_id, target_kind, target_id, content_id, revision, ordinal);

ALTER TABLE ONLY revision_reference_uses
    ADD CONSTRAINT revision_reference_uses_site_id_content_id_revision_ordinal_key UNIQUE (site_id, content_id, revision, ordinal);

ALTER TABLE ONLY revision_shared_editions
    ADD CONSTRAINT revision_shared_editions_pkey PRIMARY KEY (content_id, revision);

ALTER TABLE ONLY revision_usage_sets
    ADD CONSTRAINT revision_usage_sets_pkey PRIMARY KEY (site_id, content_id, revision);

ALTER TABLE ONLY routes
    ADD CONSTRAINT routes_pkey PRIMARY KEY (site_id, host_id, normalized_path);

ALTER TABLE ONLY schema_gallery_fields
    ADD CONSTRAINT schema_gallery_fields_pkey PRIMARY KEY (type_id, schema_version, field_id);

ALTER TABLE ONLY schema_versions
    ADD CONSTRAINT schema_versions_pkey PRIMARY KEY (type_id, schema_version);

ALTER TABLE ONLY search_settings
    ADD CONSTRAINT search_settings_pkey PRIMARY KEY (site_id, host_id);

ALTER TABLE ONLY section_public_approvals
    ADD CONSTRAINT section_public_approvals_pkey PRIMARY KEY (site_id, content_id, revision);

ALTER TABLE ONLY security_events
    ADD CONSTRAINT security_events_pkey PRIMARY KEY (site_id, event_id);

ALTER TABLE ONLY security_ip_rules
    ADD CONSTRAINT security_ip_rules_pkey PRIMARY KEY (site_id, rule_id);

ALTER TABLE ONLY security_ip_rules
    ADD CONSTRAINT security_ip_rules_site_id_network_key UNIQUE (site_id, network);

ALTER TABLE ONLY shared_field_editions
    ADD CONSTRAINT shared_field_editions_pkey PRIMARY KEY (edition_id);

ALTER TABLE ONLY sign_in_limits
    ADD CONSTRAINT sign_in_limits_pkey PRIMARY KEY (site_id, bucket);

ALTER TABLE ONLY site_account_audit
    ADD CONSTRAINT site_account_audit_pkey PRIMARY KEY (site_id, audit_id);

ALTER TABLE ONLY site_api_key_admission
    ADD CONSTRAINT site_api_key_admission_pkey PRIMARY KEY (site_id, kind);

ALTER TABLE ONLY site_api_key_events
    ADD CONSTRAINT site_api_key_events_pkey PRIMARY KEY (site_id, event_id);

ALTER TABLE ONLY site_api_keys
    ADD CONSTRAINT site_api_keys_pkey PRIMARY KEY (site_id, key_id);

ALTER TABLE ONLY site_general_settings
    ADD CONSTRAINT site_general_settings_pkey PRIMARY KEY (site_id);

ALTER TABLE ONLY site_installation
    ADD CONSTRAINT site_installation_pkey PRIMARY KEY (singleton);

ALTER TABLE ONLY site_mail_settings
    ADD CONSTRAINT site_mail_settings_pkey PRIMARY KEY (site_id);

ALTER TABLE ONLY site_option_editions
    ADD CONSTRAINT site_option_editions_pkey PRIMARY KEY (site_id, page_key, locale);

ALTER TABLE ONLY site_option_pages
    ADD CONSTRAINT site_option_pages_pkey PRIMARY KEY (site_id, page_key);

ALTER TABLE ONLY site_roles
    ADD CONSTRAINT site_roles_pkey PRIMARY KEY (site_id, role_id);

ALTER TABLE ONLY site_seo_noindex_types
    ADD CONSTRAINT site_seo_noindex_types_pkey PRIMARY KEY (site_id, type_key);

ALTER TABLE ONLY site_seo_settings
    ADD CONSTRAINT site_seo_settings_pkey PRIMARY KEY (site_id);

ALTER TABLE ONLY site_user_devices
    ADD CONSTRAINT site_user_devices_pkey PRIMARY KEY (site_id, user_id, device_digest);

ALTER TABLE ONLY site_user_grant_changes
    ADD CONSTRAINT site_user_grant_changes_pkey PRIMARY KEY (site_id, user_id, version);

ALTER TABLE ONLY site_user_preferences
    ADD CONSTRAINT site_user_preferences_pkey PRIMARY KEY (site_id, user_id, preference_key);

ALTER TABLE ONLY site_user_recovery_codes
    ADD CONSTRAINT site_user_recovery_codes_pkey PRIMARY KEY (site_id, user_id, code_digest);

ALTER TABLE ONLY site_user_recovery_confirmations
    ADD CONSTRAINT site_user_recovery_confirmations_pkey PRIMARY KEY (site_id, user_id);

ALTER TABLE ONLY site_user_recovery_confirmations
    ADD CONSTRAINT site_user_recovery_confirmations_site_id_mail_id_key UNIQUE (site_id, mail_id);

ALTER TABLE ONLY site_user_recovery_confirmations
    ADD CONSTRAINT site_user_recovery_confirmations_site_id_token_digest_key UNIQUE (site_id, token_digest);

ALTER TABLE ONLY site_user_recovery
    ADD CONSTRAINT site_user_recovery_pkey PRIMARY KEY (site_id, user_id);

ALTER TABLE ONLY site_user_recovery
    ADD CONSTRAINT site_user_recovery_site_id_mail_id_key UNIQUE (site_id, mail_id);

ALTER TABLE ONLY site_user_recovery
    ADD CONSTRAINT site_user_recovery_site_id_token_digest_key UNIQUE (site_id, token_digest);

ALTER TABLE ONLY site_user_totp
    ADD CONSTRAINT site_user_totp_pkey PRIMARY KEY (site_id, user_id);

ALTER TABLE ONLY site_users
    ADD CONSTRAINT site_users_pkey PRIMARY KEY (site_id, user_id);

ALTER TABLE ONLY site_users
    ADD CONSTRAINT site_users_site_id_username_key UNIQUE (site_id, username);

ALTER TABLE ONLY storage_upgrades
    ADD CONSTRAINT storage_upgrades_pkey PRIMARY KEY (upgrade_key);

ALTER TABLE ONLY taxonomy_field_editions
    ADD CONSTRAINT taxonomy_field_editions_pkey PRIMARY KEY (site_id, kind, group_key, term_id, locale);

ALTER TABLE ONLY taxonomy_field_groups
    ADD CONSTRAINT taxonomy_field_groups_pkey PRIMARY KEY (site_id, kind, group_key);

ALTER TABLE ONLY taxonomy_localizations
    ADD CONSTRAINT taxonomy_localizations_pkey PRIMARY KEY (site_id, locale, term_id);

ALTER TABLE ONLY taxonomy_localizations
    ADD CONSTRAINT taxonomy_localizations_site_id_locale_kind_normalized_slug_key UNIQUE (site_id, locale, kind, normalized_slug);

ALTER TABLE ONLY taxonomy_slug_claims
    ADD CONSTRAINT taxonomy_slug_claims_pkey PRIMARY KEY (site_id, locale, kind, normalized_slug);

ALTER TABLE ONLY taxonomy_terms
    ADD CONSTRAINT taxonomy_terms_pkey PRIMARY KEY (site_id, term_id);

ALTER TABLE ONLY taxonomy_terms
    ADD CONSTRAINT taxonomy_terms_site_id_term_id_kind_key UNIQUE (site_id, term_id, kind);

ALTER TABLE ONLY term_assignments
    ADD CONSTRAINT term_assignments_pkey PRIMARY KEY (content_id, revision, term_id);

ALTER TABLE ONLY theme_activations
    ADD CONSTRAINT theme_activations_pkey PRIMARY KEY (site_id, generation);

ALTER TABLE ONLY translation_groups
    ADD CONSTRAINT translation_groups_pkey PRIMARY KEY (translation_group_id);

ALTER TABLE ONLY translation_groups
    ADD CONSTRAINT translation_groups_translation_group_id_site_id_type_id_key UNIQUE (translation_group_id, site_id, type_id);

ALTER TABLE ONLY type_provision_steps
    ADD CONSTRAINT type_provision_steps_pkey PRIMARY KEY (type_id, step_name);

ALTER TABLE ONLY type_schema_updates
    ADD CONSTRAINT type_schema_updates_pkey PRIMARY KEY (type_id);

ALTER TABLE ONLY user_field_editions
    ADD CONSTRAINT user_field_editions_pkey PRIMARY KEY (site_id, user_id, group_key);

ALTER TABLE ONLY user_field_groups
    ADD CONSTRAINT user_field_groups_pkey PRIMARY KEY (site_id, group_key);

ALTER TABLE ONLY user_sessions
    ADD CONSTRAINT user_sessions_pkey PRIMARY KEY (site_id, token_digest);

ALTER TABLE ONLY wordpress_event_feed_identities
    ADD CONSTRAINT wordpress_event_feed_identities_pkey PRIMARY KEY (content_id, site_id, host_id);

ALTER TABLE ONLY wordpress_event_feed_identities
    ADD CONSTRAINT wordpress_event_feed_identities_site_id_host_id_atom_id_key UNIQUE (site_id, host_id, atom_id);

ALTER TABLE ONLY wordpress_event_feed_identities
    ADD CONSTRAINT wordpress_event_feed_identities_site_id_host_id_rss_guid_key UNIQUE (site_id, host_id, rss_guid);

ALTER TABLE ONLY wordpress_event_feed_imports
    ADD CONSTRAINT wordpress_event_feed_imports_pkey PRIMARY KEY (site_id, host_id);

ALTER TABLE ONLY wordpress_feed_identities
    ADD CONSTRAINT wordpress_feed_identities_pkey PRIMARY KEY (content_id, site_id, host_id);

ALTER TABLE ONLY wordpress_feed_identities
    ADD CONSTRAINT wordpress_feed_identities_site_id_host_id_atom_id_key UNIQUE (site_id, host_id, atom_id);

ALTER TABLE ONLY wordpress_feed_identities
    ADD CONSTRAINT wordpress_feed_identities_site_id_host_id_rss_guid_key UNIQUE (site_id, host_id, rss_guid);

ALTER TABLE ONLY wordpress_feed_imports
    ADD CONSTRAINT wordpress_feed_imports_pkey PRIMARY KEY (site_id, host_id);

ALTER TABLE ONLY wordpress_import_items
    ADD CONSTRAINT wordpress_import_items_content_id_key UNIQUE (content_id);

ALTER TABLE ONLY wordpress_import_items
    ADD CONSTRAINT wordpress_import_items_pkey PRIMARY KEY (site_id, source_key, external_id);

ALTER TABLE ONLY wordpress_revision_attribution
    ADD CONSTRAINT wordpress_revision_attribution_pkey PRIMARY KEY (content_id, revision);

CREATE INDEX block_patterns_creator ON block_patterns USING btree (site_id, created_by);

CREATE INDEX consent_receipts_expiry ON consent_receipts USING btree (site_id, expires_at);

CREATE INDEX content_purges_site_time_idx ON content_purges USING btree (site_id, purged_at, content_id);

CREATE INDEX content_quality_article_queue ON content_quality_findings USING btree (site_id, content_id, finding_id);

CREATE INDEX content_quality_assignee_queue ON content_quality_findings USING btree (site_id, assignee_id, state, finding_id);

CREATE INDEX content_quality_pending_ready ON content_quality_pending USING btree (site_id, available_at, content_id);

CREATE INDEX content_quality_queue ON content_quality_findings USING btree (site_id, state, finding_id);

CREATE INDEX content_search_terms_lookup_idx ON content_search_terms USING btree (scope, term, content_id);

CREATE INDEX content_trash_idx ON content_items USING btree (site_id, trashed, content_id);

CREATE INDEX discussion_comments_list ON discussion_comments USING btree (site_id, content_id, created_at, comment_id);

CREATE INDEX discussion_comments_status_list ON discussion_comments USING btree (site_id, content_id, status, created_at, comment_id);

CREATE INDEX download_account_usage_account_idx ON download_account_usage USING btree (site_id, account_id);

CREATE INDEX download_audit_package_time_idx ON download_audit USING btree (site_id, package_id, occurred_at);

CREATE INDEX download_audit_site_time_idx ON download_audit USING btree (site_id, occurred_at, audit_id);

CREATE INDEX download_grant_account_idx ON download_grants USING btree (site_id, account_id) WHERE (account_id IS NOT NULL);

CREATE UNIQUE INDEX download_grants_terms_scope ON download_grants USING btree (site_id, package_id, grant_id);

CREATE INDEX editorial_mcp_expiry ON editorial_mcp_connections USING btree (site_id, expires_at, connection_id);

CREATE INDEX editorial_media_idx ON private_file_versions USING btree (site_id, version_id) WHERE (editorial = true);

CREATE INDEX editorial_media_name_idx ON private_file_versions USING btree (site_id, display_name varchar_pattern_ops, version_id) WHERE (editorial = true);

CREATE INDEX editorial_review_assigned_queue ON editorial_reviews USING btree (site_id, reviewer_id, review_id);

CREATE INDEX editorial_review_comment_page ON editorial_review_comments USING btree (site_id, review_id, comment_id);

CREATE INDEX editorial_review_content_queue ON editorial_reviews USING btree (site_id, content_id, review_id);

CREATE UNIQUE INDEX editorial_review_site_queue ON editorial_reviews USING btree (site_id, review_id);

CREATE INDEX editorial_review_state_queue ON editorial_reviews USING btree (site_id, state, review_id);

CREATE INDEX federated_attempt_expiry ON federated_attempts USING btree (site_id, expires_at);

CREATE INDEX form_receipt_locale_idx ON form_submissions USING btree (site_id, submission_locale, form_key, submission_id);

CREATE INDEX image_description_terms_lookup_idx ON image_description_terms USING btree (site_id, term, version_id);

CREATE INDEX image_jobs_newest ON image_jobs USING btree (site_id, created_at, job_id);

CREATE INDEX image_jobs_ready ON image_jobs USING btree (site_id, provider_fingerprint, state, available_at, job_id);

CREATE INDEX import_jobs_recent_idx ON import_jobs USING btree (site_id, created_at);

CREATE INDEX mail_attempt_receipt ON mail_attempts USING btree (site_id, provider, provider_receipt);

CREATE INDEX mail_failure_alerts_due ON mail_failure_alerts USING btree (site_id, delivery_state, available_at, event_id);

CREATE INDEX mail_intents_ready ON mail_intents USING btree (site_id, state, available_at, mail_id);

CREATE INDEX mail_intents_recipient ON mail_intents USING btree (site_id, recipient_digest, mail_id);

CREATE INDEX mail_intents_state_listing ON mail_intents USING btree (state, site_id, mail_id);

CREATE INDEX mail_worker_reports_recent ON mail_worker_reports USING btree (site_id, reported_at);

CREATE INDEX media_name_idx ON private_file_versions USING btree (site_id, display_name varchar_pattern_ops, version_id);

CREATE INDEX media_rights_expiry ON media_rights USING btree (site_id, is_current, expires_at, version_id, territory);

CREATE INDEX media_rights_territory_expiry ON media_rights USING btree (site_id, is_current, territory, expires_at, version_id);

CREATE INDEX navigation_locations_menu ON navigation_locations USING btree (site_id, locale, menu_key);

CREATE INDEX outbox_deliveries_event_listing ON outbox_deliveries USING btree (event_id, site_id, consumer);

CREATE INDEX outbox_deliveries_ready ON outbox_deliveries USING btree (site_id, consumer, state, available_at, event_id);

CREATE INDEX outbox_publication_lookup ON outbox USING btree (content_id, publication_generation) WHERE (((event_name)::text = 'content.published'::text) AND (event_version = 1));

CREATE UNIQUE INDEX outbox_site_event ON outbox USING btree (site_id, event_id);

CREATE INDEX pending_image_index_policy ON published_items USING btree (content_id) WHERE (noimageindex IS NULL);

CREATE INDEX postmark_events_expiry ON postmark_events USING btree (site_id, expires_at, event_id);

CREATE INDEX postmark_events_pending ON postmark_events USING btree (site_id, generation, state, next_attempt_at, event_id);

CREATE INDEX preview_grants_item_idx ON preview_grants USING btree (site_id, content_id);

CREATE INDEX private_blob_releases_time_idx ON private_blob_releases USING btree (released_at, checksum);

CREATE INDEX publication_schedules_actor_withdrawal ON publication_schedules USING btree (site_id, actor_id) WHERE (((state)::text = 'pending'::text) AND ((action)::text = 'withdraw'::text));

CREATE INDEX publication_schedules_due ON publication_schedules USING btree (site_id, state, due_at, schedule_id);

CREATE INDEX published_archive_idx ON published_items USING btree (site_id, locale, visibility, published_at, content_id);

CREATE INDEX published_field_values_boolean_idx ON published_field_values USING btree (field_id, boolean_value, content_id, revision) WHERE (boolean_value IS NOT NULL);

CREATE INDEX published_field_values_date_idx ON published_field_values USING btree (field_id, date_value, content_id, revision) WHERE (date_value IS NOT NULL);

CREATE INDEX published_field_values_decimal_idx ON published_field_values USING btree (field_id, decimal_value, content_id, revision) WHERE (decimal_value IS NOT NULL);

CREATE INDEX published_field_values_instant_idx ON published_field_values USING btree (field_id, instant_value, content_id, revision) WHERE (instant_value IS NOT NULL);

CREATE INDEX published_field_values_integer_idx ON published_field_values USING btree (field_id, integer_value, content_id, revision) WHERE (integer_value IS NOT NULL);

CREATE INDEX published_field_values_parent_idx ON published_field_values USING btree (content_id, parent_value_id, field_id, ordinal);

CREATE INDEX published_field_values_price_idx ON published_field_values USING btree (field_id, currency, decimal_value, content_id, revision) WHERE ((currency IS NOT NULL) AND (decimal_value IS NOT NULL));

CREATE INDEX published_field_values_reference_idx ON published_field_values USING btree (field_id, reference_value, content_id, revision) WHERE (reference_value IS NOT NULL);

CREATE INDEX published_field_values_text_hash_idx ON published_field_values USING btree (field_id, text_hash, content_id, revision) WHERE (text_hash IS NOT NULL);

CREATE INDEX published_host_archive_idx ON published_items USING btree (site_id, host_id, locale, visibility, published_at, content_id);

CREATE INDEX published_host_type_archive_idx ON published_items USING btree (site_id, host_id, locale, visibility, type_id, published_at, content_id);

CREATE INDEX published_redirect_destinations_idx ON published_items USING btree (site_id, host_id, visibility, content_id);

CREATE INDEX published_sticky_archive_idx ON published_items USING btree (site_id, host_id, locale, visibility, sticky, published_at, content_id);

CREATE INDEX published_sticky_posts_idx ON published_items USING btree (site_id, host_id, locale, visibility, type_id, sticky, published_at, content_id);

CREATE INDEX published_type_visibility_content_idx ON published_items USING btree (type_id, visibility, content_id);

CREATE INDEX published_wordpress_feed_idx ON published_items USING btree (site_id, host_id, visibility, type_id, wordpress_feed_member, published_at, content_id);

CREATE INDEX remote_mcp_actor ON remote_mcp_grants USING btree (site_id, actor_id, grant_id);

CREATE UNIQUE INDEX remote_mcp_code_digest ON remote_mcp_grants USING btree (site_id, code_digest);

CREATE INDEX remote_mcp_grant_expiry ON remote_mcp_grants USING btree (site_id, expires_at, grant_id);

CREATE INDEX remote_mcp_pending_expiry ON remote_mcp_pending USING btree (site_id, expires_at, pending_id);

CREATE INDEX remote_mcp_site_grants_expiry ON remote_mcp_site_grants USING btree (site_id, expires_at, grant_id);

CREATE UNIQUE INDEX remote_mcp_token_digest ON remote_mcp_grants USING btree (site_id, token_digest);

CREATE INDEX revision_gallery_images_version_idx ON revision_gallery_images USING btree (site_id, version_id);

CREATE INDEX revision_inline_images_version_idx ON revision_inline_images USING btree (site_id, version_id);

CREATE INDEX routes_owner_idx ON routes USING btree (content_id, site_id);

CREATE INDEX routes_redirect_listing_idx ON routes USING btree (content_id, site_id, host_id, kind, normalized_path);

CREATE INDEX security_events_address ON security_events USING btree (site_id, address, last_at);

CREATE INDEX security_events_recent ON security_events USING btree (site_id, last_at);

CREATE INDEX security_ip_rules_expiry ON security_ip_rules USING btree (site_id, expires_at);

CREATE INDEX shared_edition_group ON shared_field_editions USING btree (translation_group_id, site_id, type_id, created_at, edition_id);

CREATE INDEX sign_in_limits_expiry ON sign_in_limits USING btree (expires_at);

CREATE INDEX sign_in_limits_site_expiry ON sign_in_limits USING btree (site_id, expires_at, bucket);

CREATE INDEX site_account_audit_role ON site_account_audit USING btree (site_id, role_id, audit_id);

CREATE INDEX site_account_audit_user ON site_account_audit USING btree (site_id, user_id, audit_id);

CREATE INDEX site_api_key_events_key ON site_api_key_events USING btree (site_id, key_id, created_at, event_id);

CREATE INDEX site_api_key_events_pool ON site_api_key_events USING btree (site_id, pool, created_at, event_id);

CREATE INDEX site_api_keys_owner ON site_api_keys USING btree (site_id, owner_id, key_id);

CREATE INDEX site_user_devices_seen ON site_user_devices USING btree (site_id, last_seen_at);

CREATE INDEX site_users_custom_role_idx ON site_users USING btree (site_id, custom_role);

CREATE INDEX sitemap_public_index ON published_items USING btree (site_id, host_id, visibility, noindex, content_id);

CREATE INDEX taxonomy_localizations_term_locale_idx ON taxonomy_localizations USING btree (site_id, term_id, locale);

CREATE INDEX taxonomy_slug_claims_owner_idx ON taxonomy_slug_claims USING btree (site_id, locale, term_id, normalized_slug);

CREATE INDEX taxonomy_term_parent_idx ON taxonomy_terms USING btree (site_id, parent_id, kind) WHERE (parent_id IS NOT NULL);

CREATE INDEX term_assignments_term ON term_assignments USING btree (site_id, term_id, content_id, revision);

CREATE INDEX user_field_editions_group_idx ON user_field_editions USING btree (site_id, group_key, user_id);

CREATE INDEX user_sessions_user_expiry ON user_sessions USING btree (site_id, user_id, expires_at);

ALTER TABLE ONLY analytics_article_days
    ADD CONSTRAINT analytics_article_days_site_id_utc_day_host_id_fkey FOREIGN KEY (site_id, utc_day, host_id) REFERENCES analytics_days(site_id, utc_day, host_id) ON DELETE CASCADE;

ALTER TABLE ONLY analytics_listing_days
    ADD CONSTRAINT analytics_listing_days_site_id_utc_day_host_id_fkey FOREIGN KEY (site_id, utc_day, host_id) REFERENCES analytics_days(site_id, utc_day, host_id) ON DELETE CASCADE;

ALTER TABLE ONLY analytics_referrer_days
    ADD CONSTRAINT analytics_referrer_days_site_id_utc_day_host_id_fkey FOREIGN KEY (site_id, utc_day, host_id) REFERENCES analytics_days(site_id, utc_day, host_id) ON DELETE CASCADE;

ALTER TABLE ONLY analytics_search_days
    ADD CONSTRAINT analytics_search_days_site_id_utc_day_host_id_fkey FOREIGN KEY (site_id, utc_day, host_id) REFERENCES analytics_days(site_id, utc_day, host_id) ON DELETE CASCADE;

ALTER TABLE ONLY article_password_policies
    ADD CONSTRAINT article_password_policies_content_id_site_id_fkey FOREIGN KEY (content_id, site_id) REFERENCES content_items(content_id, site_id) ON DELETE CASCADE;

ALTER TABLE ONLY article_quality_policies
    ADD CONSTRAINT article_quality_policies_content_id_site_id_fkey FOREIGN KEY (content_id, site_id) REFERENCES content_items(content_id, site_id);

ALTER TABLE ONLY article_quality_policies
    ADD CONSTRAINT article_quality_policies_source_content_id_site_id_fkey FOREIGN KEY (source_content_id, site_id) REFERENCES content_items(content_id, site_id);

ALTER TABLE ONLY article_quality_policies
    ADD CONSTRAINT article_quality_policies_source_content_id_source_revision_fkey FOREIGN KEY (source_content_id, source_revision) REFERENCES article_revisions(content_id, revision);

ALTER TABLE ONLY article_revisions
    ADD CONSTRAINT article_revisions_content_id_type_id_fkey FOREIGN KEY (content_id, type_id) REFERENCES content_items(content_id, type_id);

ALTER TABLE ONLY article_revisions
    ADD CONSTRAINT article_revisions_type_id_schema_version_fkey FOREIGN KEY (type_id, schema_version) REFERENCES schema_versions(type_id, schema_version);

ALTER TABLE ONLY article_seo_focus
    ADD CONSTRAINT article_seo_focus_content_id_site_id_fkey FOREIGN KEY (content_id, site_id) REFERENCES content_items(content_id, site_id);

ALTER TABLE ONLY audit_entries
    ADD CONSTRAINT audit_entries_content_id_site_id_fkey FOREIGN KEY (content_id, site_id) REFERENCES content_items(content_id, site_id);

ALTER TABLE ONLY block_patterns
    ADD CONSTRAINT block_patterns_site_id_created_by_fkey FOREIGN KEY (site_id, created_by) REFERENCES site_users(site_id, user_id) ON DELETE CASCADE;

ALTER TABLE ONLY consent_receipts
    ADD CONSTRAINT consent_receipts_site_id_epoch_policy_version_fkey FOREIGN KEY (site_id, epoch, policy_version) REFERENCES consent_policies(site_id, epoch, policy_version);

ALTER TABLE ONLY content_items
    ADD CONSTRAINT content_items_translation_group_id_site_id_type_id_fkey FOREIGN KEY (translation_group_id, site_id, type_id) REFERENCES translation_groups(translation_group_id, site_id, type_id);

ALTER TABLE ONLY content_items
    ADD CONSTRAINT content_items_type_id_site_id_fkey FOREIGN KEY (type_id, site_id) REFERENCES content_types(type_id, site_id);

ALTER TABLE ONLY content_promotion_links
    ADD CONSTRAINT content_promotion_links_target_content_id_site_id_fkey FOREIGN KEY (target_content_id, site_id) REFERENCES content_items(content_id, site_id);

ALTER TABLE ONLY content_promotion_receipts
    ADD CONSTRAINT content_promotion_receipts_site_id_actor_id_fkey FOREIGN KEY (site_id, actor_id) REFERENCES site_users(site_id, user_id);

ALTER TABLE ONLY content_quality_findings
    ADD CONSTRAINT content_quality_findings_content_id_site_id_fkey FOREIGN KEY (content_id, site_id) REFERENCES content_items(content_id, site_id);

ALTER TABLE ONLY content_quality_findings
    ADD CONSTRAINT content_quality_findings_site_id_assignee_id_fkey FOREIGN KEY (site_id, assignee_id) REFERENCES site_users(site_id, user_id);

ALTER TABLE ONLY content_quality_pending
    ADD CONSTRAINT content_quality_pending_content_id_site_id_fkey FOREIGN KEY (content_id, site_id) REFERENCES content_items(content_id, site_id);

ALTER TABLE ONLY content_search_documents
    ADD CONSTRAINT content_search_documents_content_id_revision_fkey FOREIGN KEY (content_id, revision) REFERENCES article_revisions(content_id, revision) ON DELETE CASCADE;

ALTER TABLE ONLY content_search_terms
    ADD CONSTRAINT content_search_terms_content_id_scope_fkey FOREIGN KEY (content_id, scope) REFERENCES content_search_documents(content_id, scope) ON DELETE CASCADE;

ALTER TABLE ONLY content_syndication_subscriptions
    ADD CONSTRAINT content_syndication_subscriptions_content_id_site_id_fkey FOREIGN KEY (content_id, site_id) REFERENCES content_items(content_id, site_id);

ALTER TABLE ONLY content_syndication_subscriptions
    ADD CONSTRAINT content_syndication_subscriptions_site_id_consented_by_fkey FOREIGN KEY (site_id, consented_by) REFERENCES site_users(site_id, user_id);

ALTER TABLE ONLY content_syndication_updates
    ADD CONSTRAINT content_syndication_updates_site_id_content_id_fkey FOREIGN KEY (site_id, content_id) REFERENCES content_syndication_subscriptions(site_id, content_id);

ALTER TABLE ONLY content_syndication_updates
    ADD CONSTRAINT content_syndication_updates_site_id_decided_by_fkey FOREIGN KEY (site_id, decided_by) REFERENCES site_users(site_id, user_id);

ALTER TABLE ONLY content_syndication_updates
    ADD CONSTRAINT content_syndication_updates_site_id_submitted_by_fkey FOREIGN KEY (site_id, submitted_by) REFERENCES site_users(site_id, user_id);

ALTER TABLE ONLY content_type_archive_redirects
    ADD CONSTRAINT content_type_archive_redirects_type_id_site_id_fkey FOREIGN KEY (type_id, site_id) REFERENCES content_types(type_id, site_id) ON DELETE CASCADE;

ALTER TABLE ONLY content_type_archives
    ADD CONSTRAINT content_type_archives_type_id_site_id_fkey FOREIGN KEY (type_id, site_id) REFERENCES content_types(type_id, site_id) ON DELETE CASCADE;

ALTER TABLE ONLY content_type_settings
    ADD CONSTRAINT content_type_settings_type_id_site_id_fkey FOREIGN KEY (type_id, site_id) REFERENCES content_types(type_id, site_id) ON DELETE CASCADE;

ALTER TABLE ONLY discussion_comments
    ADD CONSTRAINT discussion_comments_content_id_site_id_fkey FOREIGN KEY (content_id, site_id) REFERENCES content_items(content_id, site_id);

ALTER TABLE ONLY discussion_comments
    ADD CONSTRAINT discussion_comments_site_id_content_id_parent_id_fkey FOREIGN KEY (site_id, content_id, parent_id) REFERENCES discussion_comments(site_id, content_id, comment_id);

ALTER TABLE ONLY discussion_comments
    ADD CONSTRAINT discussion_comments_site_id_source_key_source_post_id_fkey FOREIGN KEY (site_id, source_key, source_post_id) REFERENCES wordpress_import_items(site_id, source_key, external_id);

ALTER TABLE ONLY discussion_moderation_audit
    ADD CONSTRAINT discussion_moderation_audit_site_id_content_id_comment_id_fkey FOREIGN KEY (site_id, content_id, comment_id) REFERENCES discussion_comments(site_id, content_id, comment_id);

ALTER TABLE ONLY discussion_policies
    ADD CONSTRAINT discussion_policies_content_id_site_id_fkey FOREIGN KEY (content_id, site_id) REFERENCES content_items(content_id, site_id);

ALTER TABLE ONLY discussion_policy_audit
    ADD CONSTRAINT discussion_policy_audit_site_id_content_id_fkey FOREIGN KEY (site_id, content_id) REFERENCES discussion_policies(site_id, content_id);

ALTER TABLE ONLY discussion_submission_receipts
    ADD CONSTRAINT discussion_submission_receipt_site_id_content_id_comment_i_fkey FOREIGN KEY (site_id, content_id, comment_id) REFERENCES discussion_comments(site_id, content_id, comment_id);

ALTER TABLE ONLY documentation_import_editions
    ADD CONSTRAINT documentation_import_editions_site_id_software_release_fkey FOREIGN KEY (site_id, software_release) REFERENCES documentation_import_releases(site_id, software_release);

ALTER TABLE ONLY documentation_import_receipts
    ADD CONSTRAINT documentation_import_receipts_site_id_actor_id_fkey FOREIGN KEY (site_id, actor_id) REFERENCES site_users(site_id, user_id);

ALTER TABLE ONLY documentation_import_releases
    ADD CONSTRAINT documentation_import_releases_type_id_site_id_fkey FOREIGN KEY (type_id, site_id) REFERENCES content_types(type_id, site_id);

ALTER TABLE ONLY download_account_usage
    ADD CONSTRAINT download_account_usage_site_id_account_id_fkey FOREIGN KEY (site_id, account_id) REFERENCES site_users(site_id, user_id);

ALTER TABLE ONLY download_account_usage
    ADD CONSTRAINT download_account_usage_site_id_package_id_fkey FOREIGN KEY (site_id, package_id) REFERENCES download_packages(site_id, package_id);

ALTER TABLE ONLY download_audit
    ADD CONSTRAINT download_audit_site_id_grant_id_fkey FOREIGN KEY (site_id, grant_id) REFERENCES download_grants(site_id, grant_id);

ALTER TABLE ONLY download_audit
    ADD CONSTRAINT download_audit_site_id_package_id_fkey FOREIGN KEY (site_id, package_id) REFERENCES download_packages(site_id, package_id);

ALTER TABLE ONLY download_grants
    ADD CONSTRAINT download_grant_account_fk FOREIGN KEY (site_id, account_id) REFERENCES site_users(site_id, user_id);

ALTER TABLE ONLY download_grants
    ADD CONSTRAINT download_grants_site_id_package_id_version_id_fkey FOREIGN KEY (site_id, package_id, version_id) REFERENCES download_package_files(site_id, package_id, version_id);

ALTER TABLE ONLY download_package_files
    ADD CONSTRAINT download_package_files_site_id_package_id_fkey FOREIGN KEY (site_id, package_id) REFERENCES download_packages(site_id, package_id);

ALTER TABLE ONLY download_package_files
    ADD CONSTRAINT download_package_files_site_id_version_id_fkey FOREIGN KEY (site_id, version_id) REFERENCES private_file_versions(site_id, version_id);

ALTER TABLE ONLY download_package_passwords
    ADD CONSTRAINT download_package_passwords_site_id_package_id_fkey FOREIGN KEY (site_id, package_id) REFERENCES download_packages(site_id, package_id);

ALTER TABLE ONLY download_package_terms
    ADD CONSTRAINT download_package_terms_site_id_package_id_fkey FOREIGN KEY (site_id, package_id) REFERENCES download_packages(site_id, package_id);

ALTER TABLE ONLY download_packages
    ADD CONSTRAINT download_packages_content_id_site_id_fkey FOREIGN KEY (content_id, site_id) REFERENCES content_items(content_id, site_id);

ALTER TABLE ONLY download_terms_acceptances
    ADD CONSTRAINT download_terms_acceptances_site_id_package_id_grant_id_fkey FOREIGN KEY (site_id, package_id, grant_id) REFERENCES download_grants(site_id, package_id, grant_id);

ALTER TABLE ONLY download_terms_acceptances
    ADD CONSTRAINT download_terms_acceptances_site_id_package_id_version_fkey FOREIGN KEY (site_id, package_id, version) REFERENCES download_package_terms(site_id, package_id, version);

ALTER TABLE ONLY editorial_campaign_members
    ADD CONSTRAINT editorial_campaign_members_content_id_site_id_fkey FOREIGN KEY (content_id, site_id) REFERENCES content_items(content_id, site_id);

ALTER TABLE ONLY editorial_campaign_members
    ADD CONSTRAINT editorial_campaign_members_site_id_campaign_id_fkey FOREIGN KEY (site_id, campaign_id) REFERENCES editorial_campaigns(site_id, campaign_id) ON DELETE CASCADE;

ALTER TABLE ONLY editorial_campaigns
    ADD CONSTRAINT editorial_campaigns_site_id_proposer_id_fkey FOREIGN KEY (site_id, proposer_id) REFERENCES site_users(site_id, user_id);

ALTER TABLE ONLY editorial_campaigns
    ADD CONSTRAINT editorial_campaigns_site_id_publisher_id_fkey FOREIGN KEY (site_id, publisher_id) REFERENCES site_users(site_id, user_id);

ALTER TABLE ONLY editorial_mcp_connections
    ADD CONSTRAINT editorial_mcp_connections_content_id_site_id_fkey FOREIGN KEY (content_id, site_id) REFERENCES content_items(content_id, site_id) ON DELETE CASCADE;

ALTER TABLE ONLY editorial_mcp_connections
    ADD CONSTRAINT editorial_mcp_connections_site_id_actor_id_fkey FOREIGN KEY (site_id, actor_id) REFERENCES site_users(site_id, user_id) ON DELETE CASCADE;

ALTER TABLE ONLY editorial_review_comments
    ADD CONSTRAINT editorial_review_comments_site_id_author_id_fkey FOREIGN KEY (site_id, author_id) REFERENCES site_users(site_id, user_id);

ALTER TABLE ONLY editorial_review_comments
    ADD CONSTRAINT editorial_review_comments_site_id_review_id_fkey FOREIGN KEY (site_id, review_id) REFERENCES editorial_reviews(site_id, review_id);

ALTER TABLE ONLY editorial_reviews
    ADD CONSTRAINT editorial_reviews_content_id_revision_fkey FOREIGN KEY (content_id, revision) REFERENCES article_revisions(content_id, revision);

ALTER TABLE ONLY editorial_reviews
    ADD CONSTRAINT editorial_reviews_content_id_site_id_fkey FOREIGN KEY (content_id, site_id) REFERENCES content_items(content_id, site_id);

ALTER TABLE ONLY editorial_reviews
    ADD CONSTRAINT editorial_reviews_site_id_decided_by_fkey FOREIGN KEY (site_id, decided_by) REFERENCES site_users(site_id, user_id);

ALTER TABLE ONLY editorial_reviews
    ADD CONSTRAINT editorial_reviews_site_id_requester_id_fkey FOREIGN KEY (site_id, requester_id) REFERENCES site_users(site_id, user_id);

ALTER TABLE ONLY editorial_reviews
    ADD CONSTRAINT editorial_reviews_site_id_reviewer_id_fkey FOREIGN KEY (site_id, reviewer_id) REFERENCES site_users(site_id, user_id);

ALTER TABLE ONLY federated_identities
    ADD CONSTRAINT federated_identities_site_id_user_id_fkey FOREIGN KEY (site_id, user_id) REFERENCES site_users(site_id, user_id);

ALTER TABLE ONLY form_submissions
    ADD CONSTRAINT form_receipt_promoted_content_fk FOREIGN KEY (promoted_content_id, site_id) REFERENCES content_items(content_id, site_id);

ALTER TABLE ONLY form_submissions
    ADD CONSTRAINT form_submissions_site_id_form_key_fkey FOREIGN KEY (site_id, form_key) REFERENCES public_forms(site_id, form_key);

ALTER TABLE ONLY form_submissions
    ADD CONSTRAINT form_submissions_type_id_schema_version_fkey FOREIGN KEY (type_id, schema_version) REFERENCES schema_versions(type_id, schema_version);

ALTER TABLE ONLY hybrid_type_upgrades
    ADD CONSTRAINT hybrid_type_upgrades_type_id_fkey FOREIGN KEY (type_id) REFERENCES content_types(type_id);

ALTER TABLE ONLY image_description_terms
    ADD CONSTRAINT image_description_terms_site_id_version_id_fkey FOREIGN KEY (site_id, version_id) REFERENCES image_descriptions(site_id, version_id) ON DELETE CASCADE;

ALTER TABLE ONLY image_descriptions
    ADD CONSTRAINT image_descriptions_site_id_version_id_fkey FOREIGN KEY (site_id, version_id) REFERENCES private_file_versions(site_id, version_id) ON DELETE CASCADE;

ALTER TABLE ONLY image_jobs
    ADD CONSTRAINT image_jobs_site_id_actor_id_fkey FOREIGN KEY (site_id, actor_id) REFERENCES site_users(site_id, user_id);

ALTER TABLE ONLY image_jobs
    ADD CONSTRAINT image_jobs_site_id_version_id_fkey FOREIGN KEY (site_id, version_id) REFERENCES private_file_versions(site_id, version_id);

ALTER TABLE ONLY mail_attempts
    ADD CONSTRAINT mail_attempts_site_id_mail_id_fkey FOREIGN KEY (site_id, mail_id) REFERENCES mail_intents(site_id, mail_id);

ALTER TABLE ONLY mail_failure_alerts
    ADD CONSTRAINT mail_failure_alerts_site_id_mail_id_fkey FOREIGN KEY (site_id, mail_id) REFERENCES mail_intents(site_id, mail_id);

ALTER TABLE ONLY mail_reconciliations
    ADD CONSTRAINT mail_reconciliations_site_id_mail_id_fkey FOREIGN KEY (site_id, mail_id) REFERENCES mail_intents(site_id, mail_id);

ALTER TABLE ONLY media_rights
    ADD CONSTRAINT media_rights_site_id_changed_by_fkey FOREIGN KEY (site_id, changed_by) REFERENCES site_users(site_id, user_id);

ALTER TABLE ONLY media_rights
    ADD CONSTRAINT media_rights_site_id_version_id_fkey FOREIGN KEY (site_id, version_id) REFERENCES private_file_versions(site_id, version_id);

ALTER TABLE ONLY media_texts
    ADD CONSTRAINT media_texts_site_id_version_id_fkey FOREIGN KEY (site_id, version_id) REFERENCES private_file_versions(site_id, version_id) ON DELETE CASCADE;

ALTER TABLE ONLY module_projections
    ADD CONSTRAINT module_projections_content_id_site_id_fkey FOREIGN KEY (content_id, site_id) REFERENCES content_items(content_id, site_id);

ALTER TABLE ONLY navigation_locations
    ADD CONSTRAINT navigation_locations_site_id_locale_menu_key_fkey FOREIGN KEY (site_id, locale, menu_key) REFERENCES navigation_menus(site_id, locale, menu_key) ON DELETE CASCADE;

ALTER TABLE ONLY navigation_menu_targets
    ADD CONSTRAINT navigation_menu_targets_content_id_site_id_fkey FOREIGN KEY (content_id, site_id) REFERENCES content_items(content_id, site_id);

ALTER TABLE ONLY navigation_menu_targets
    ADD CONSTRAINT navigation_menu_targets_site_id_locale_menu_key_fkey FOREIGN KEY (site_id, locale, menu_key) REFERENCES navigation_menus(site_id, locale, menu_key) ON DELETE CASCADE;

ALTER TABLE ONLY navigation_menu_term_targets
    ADD CONSTRAINT navigation_menu_term_targets_site_id_locale_menu_key_fkey FOREIGN KEY (site_id, locale, menu_key) REFERENCES navigation_menus(site_id, locale, menu_key) ON DELETE CASCADE;

ALTER TABLE ONLY navigation_menu_term_targets
    ADD CONSTRAINT navigation_menu_term_targets_site_id_term_id_fkey FOREIGN KEY (site_id, term_id) REFERENCES taxonomy_terms(site_id, term_id);

ALTER TABLE ONLY network_directory
    ADD CONSTRAINT network_directory_primary_site_id_operator_id_fkey FOREIGN KEY (primary_site_id, operator_id) REFERENCES site_users(site_id, user_id);

ALTER TABLE ONLY network_provisions
    ADD CONSTRAINT network_provisions_primary_site_id_site_id_fkey FOREIGN KEY (primary_site_id, site_id) REFERENCES network_sites(primary_site_id, site_id);

ALTER TABLE ONLY network_site_origins
    ADD CONSTRAINT network_site_origins_primary_site_id_site_id_fkey FOREIGN KEY (primary_site_id, site_id) REFERENCES network_sites(primary_site_id, site_id);

ALTER TABLE ONLY network_sites
    ADD CONSTRAINT network_sites_primary_site_id_fkey FOREIGN KEY (primary_site_id) REFERENCES network_directory(primary_site_id);

ALTER TABLE ONLY news_publication_dates
    ADD CONSTRAINT news_publication_dates_content_id_site_id_fkey FOREIGN KEY (content_id, site_id) REFERENCES content_items(content_id, site_id);

ALTER TABLE ONLY not_found_hits
    ADD CONSTRAINT not_found_hits_site_id_utc_day_host_id_fkey FOREIGN KEY (site_id, utc_day, host_id) REFERENCES not_found_days(site_id, utc_day, host_id) ON DELETE CASCADE;

ALTER TABLE ONLY outbox
    ADD CONSTRAINT outbox_content_id_site_id_fkey FOREIGN KEY (content_id, site_id) REFERENCES content_items(content_id, site_id);

ALTER TABLE ONLY outbox_deliveries
    ADD CONSTRAINT outbox_deliveries_site_id_event_id_fkey FOREIGN KEY (site_id, event_id) REFERENCES outbox(site_id, event_id);

ALTER TABLE ONLY postmark_event_traces
    ADD CONSTRAINT postmark_event_traces_site_id_event_id_fkey FOREIGN KEY (site_id, event_id) REFERENCES postmark_events(site_id, event_id);

ALTER TABLE ONLY preview_grants
    ADD CONSTRAINT preview_grants_content_id_revision_fkey FOREIGN KEY (content_id, revision) REFERENCES article_revisions(content_id, revision) ON DELETE CASCADE;

ALTER TABLE ONLY preview_grants
    ADD CONSTRAINT preview_grants_site_id_session_digest_fkey FOREIGN KEY (site_id, session_digest) REFERENCES user_sessions(site_id, token_digest) ON DELETE CASCADE;

ALTER TABLE ONLY public_featured_media
    ADD CONSTRAINT public_featured_media_site_id_version_id_fkey FOREIGN KEY (site_id, version_id) REFERENCES private_file_versions(site_id, version_id);

ALTER TABLE ONLY public_forms
    ADD CONSTRAINT public_forms_type_id_schema_version_fkey FOREIGN KEY (type_id, schema_version) REFERENCES schema_versions(type_id, schema_version);

ALTER TABLE ONLY public_forms
    ADD CONSTRAINT public_forms_type_id_site_id_fkey FOREIGN KEY (type_id, site_id) REFERENCES content_types(type_id, site_id);

ALTER TABLE ONLY public_inline_media
    ADD CONSTRAINT public_inline_media_site_id_version_id_fkey FOREIGN KEY (site_id, version_id) REFERENCES private_file_versions(site_id, version_id);

ALTER TABLE ONLY publication_event_journal
    ADD CONSTRAINT publication_event_journal_site_id_event_id_fkey FOREIGN KEY (site_id, event_id) REFERENCES outbox(site_id, event_id);

ALTER TABLE ONLY publication_schedules
    ADD CONSTRAINT publication_schedules_content_id_site_id_fkey FOREIGN KEY (content_id, site_id) REFERENCES content_items(content_id, site_id);

ALTER TABLE ONLY publication_schedules
    ADD CONSTRAINT publication_schedules_site_id_actor_id_fkey FOREIGN KEY (site_id, actor_id) REFERENCES site_users(site_id, user_id);

ALTER TABLE ONLY published_field_values
    ADD CONSTRAINT published_field_values_content_id_parent_value_id_fkey FOREIGN KEY (content_id, parent_value_id) REFERENCES published_field_values(content_id, value_id) ON DELETE CASCADE;

ALTER TABLE ONLY published_field_values
    ADD CONSTRAINT published_field_values_content_id_type_id_revision_publica_fkey FOREIGN KEY (content_id, type_id, revision, publication_generation) REFERENCES published_items(content_id, type_id, revision, publication_generation) ON DELETE CASCADE;

ALTER TABLE ONLY published_items
    ADD CONSTRAINT published_items_content_id_site_id_type_id_locale_fkey FOREIGN KEY (content_id, site_id, type_id, locale) REFERENCES content_items(content_id, site_id, type_id, locale);

ALTER TABLE ONLY reading_posts_pages
    ADD CONSTRAINT reading_posts_pages_site_id_host_id_fkey FOREIGN KEY (site_id, host_id) REFERENCES reading_settings(site_id, host_id) ON DELETE CASCADE;

ALTER TABLE ONLY reading_site_profiles
    ADD CONSTRAINT reading_site_profiles_site_id_host_id_fkey FOREIGN KEY (site_id, host_id) REFERENCES reading_settings(site_id, host_id) ON DELETE CASCADE;

ALTER TABLE ONLY remote_mcp_pending_operations
    ADD CONSTRAINT remote_mcp_pending_operations_site_id_pending_id_fkey FOREIGN KEY (site_id, pending_id) REFERENCES remote_mcp_pending(site_id, pending_id) ON DELETE CASCADE;

ALTER TABLE ONLY remote_mcp_site_grant_operations
    ADD CONSTRAINT remote_mcp_site_grant_operations_site_id_grant_id_fkey FOREIGN KEY (site_id, grant_id) REFERENCES remote_mcp_site_grants(site_id, grant_id) ON DELETE CASCADE;

ALTER TABLE ONLY revision_gallery_images
    ADD CONSTRAINT revision_gallery_images_content_id_revision_fkey FOREIGN KEY (content_id, revision) REFERENCES article_revisions(content_id, revision) ON DELETE CASCADE;

ALTER TABLE ONLY revision_gallery_images
    ADD CONSTRAINT revision_gallery_images_site_id_version_id_fkey FOREIGN KEY (site_id, version_id) REFERENCES private_file_versions(site_id, version_id);

ALTER TABLE ONLY revision_inline_images
    ADD CONSTRAINT revision_inline_images_content_id_revision_fkey FOREIGN KEY (content_id, revision) REFERENCES article_revisions(content_id, revision) ON DELETE CASCADE;

ALTER TABLE ONLY revision_inline_images
    ADD CONSTRAINT revision_inline_images_site_id_version_id_fkey FOREIGN KEY (site_id, version_id) REFERENCES private_file_versions(site_id, version_id);

ALTER TABLE ONLY revision_reference_uses
    ADD CONSTRAINT revision_reference_uses_site_id_content_id_revision_fkey FOREIGN KEY (site_id, content_id, revision) REFERENCES revision_usage_sets(site_id, content_id, revision) ON DELETE CASCADE;

ALTER TABLE ONLY revision_shared_editions
    ADD CONSTRAINT revision_shared_editions_content_id_revision_fkey FOREIGN KEY (content_id, revision) REFERENCES article_revisions(content_id, revision);

ALTER TABLE ONLY revision_shared_editions
    ADD CONSTRAINT revision_shared_editions_edition_id_fkey FOREIGN KEY (edition_id) REFERENCES shared_field_editions(edition_id);

ALTER TABLE ONLY revision_usage_sets
    ADD CONSTRAINT revision_usage_sets_content_id_revision_fkey FOREIGN KEY (content_id, revision) REFERENCES article_revisions(content_id, revision) ON DELETE CASCADE;

ALTER TABLE ONLY revision_usage_sets
    ADD CONSTRAINT revision_usage_sets_content_id_site_id_fkey FOREIGN KEY (content_id, site_id) REFERENCES content_items(content_id, site_id) ON DELETE CASCADE;

ALTER TABLE ONLY routes
    ADD CONSTRAINT routes_content_id_site_id_fkey FOREIGN KEY (content_id, site_id) REFERENCES content_items(content_id, site_id);

ALTER TABLE ONLY schema_gallery_fields
    ADD CONSTRAINT schema_gallery_fields_type_id_schema_version_fkey FOREIGN KEY (type_id, schema_version) REFERENCES schema_versions(type_id, schema_version) ON DELETE CASCADE;

ALTER TABLE ONLY schema_versions
    ADD CONSTRAINT schema_versions_type_id_fkey FOREIGN KEY (type_id) REFERENCES content_types(type_id);

ALTER TABLE ONLY section_public_approvals
    ADD CONSTRAINT section_public_approvals_content_id_revision_fkey FOREIGN KEY (content_id, revision) REFERENCES article_revisions(content_id, revision);

ALTER TABLE ONLY section_public_approvals
    ADD CONSTRAINT section_public_approvals_content_id_site_id_fkey FOREIGN KEY (content_id, site_id) REFERENCES content_items(content_id, site_id);

ALTER TABLE ONLY shared_field_editions
    ADD CONSTRAINT shared_field_editions_translation_group_id_site_id_type_id_fkey FOREIGN KEY (translation_group_id, site_id, type_id) REFERENCES translation_groups(translation_group_id, site_id, type_id);

ALTER TABLE ONLY shared_field_editions
    ADD CONSTRAINT shared_field_editions_type_id_schema_version_fkey FOREIGN KEY (type_id, schema_version) REFERENCES schema_versions(type_id, schema_version);

ALTER TABLE ONLY site_account_audit
    ADD CONSTRAINT site_account_audit_site_id_actor_id_fkey FOREIGN KEY (site_id, actor_id) REFERENCES site_users(site_id, user_id);

ALTER TABLE ONLY site_account_audit
    ADD CONSTRAINT site_account_audit_site_id_user_id_fkey FOREIGN KEY (site_id, user_id) REFERENCES site_users(site_id, user_id);

ALTER TABLE ONLY site_api_keys
    ADD CONSTRAINT site_api_keys_site_id_owner_id_fkey FOREIGN KEY (site_id, owner_id) REFERENCES site_users(site_id, user_id);

ALTER TABLE ONLY site_option_editions
    ADD CONSTRAINT site_option_editions_site_id_page_key_fkey FOREIGN KEY (site_id, page_key) REFERENCES site_option_pages(site_id, page_key);

ALTER TABLE ONLY site_seo_noindex_types
    ADD CONSTRAINT site_seo_noindex_types_site_id_fkey FOREIGN KEY (site_id) REFERENCES site_seo_settings(site_id) ON DELETE CASCADE;

ALTER TABLE ONLY site_user_devices
    ADD CONSTRAINT site_user_devices_site_id_user_id_fkey FOREIGN KEY (site_id, user_id) REFERENCES site_users(site_id, user_id) ON DELETE CASCADE;

ALTER TABLE ONLY site_user_grant_changes
    ADD CONSTRAINT site_user_grant_changes_site_id_actor_id_fkey FOREIGN KEY (site_id, actor_id) REFERENCES site_users(site_id, user_id);

ALTER TABLE ONLY site_user_grant_changes
    ADD CONSTRAINT site_user_grant_changes_site_id_user_id_fkey FOREIGN KEY (site_id, user_id) REFERENCES site_users(site_id, user_id);

ALTER TABLE ONLY site_user_preferences
    ADD CONSTRAINT site_user_preferences_site_id_user_id_fkey FOREIGN KEY (site_id, user_id) REFERENCES site_users(site_id, user_id) ON DELETE CASCADE;

ALTER TABLE ONLY site_user_recovery_codes
    ADD CONSTRAINT site_user_recovery_codes_site_id_user_id_fkey FOREIGN KEY (site_id, user_id) REFERENCES site_user_totp(site_id, user_id) ON DELETE CASCADE;

ALTER TABLE ONLY site_user_recovery_confirmations
    ADD CONSTRAINT site_user_recovery_confirmations_site_id_user_id_fkey FOREIGN KEY (site_id, user_id) REFERENCES site_users(site_id, user_id) ON DELETE CASCADE;

ALTER TABLE ONLY site_user_recovery
    ADD CONSTRAINT site_user_recovery_site_id_user_id_fkey FOREIGN KEY (site_id, user_id) REFERENCES site_users(site_id, user_id) ON DELETE CASCADE;

ALTER TABLE ONLY site_user_totp
    ADD CONSTRAINT site_user_totp_site_id_user_id_fkey FOREIGN KEY (site_id, user_id) REFERENCES site_users(site_id, user_id) ON DELETE CASCADE;

ALTER TABLE ONLY site_users
    ADD CONSTRAINT site_users_custom_role_fk FOREIGN KEY (site_id, custom_role) REFERENCES site_roles(site_id, role_id);

ALTER TABLE ONLY taxonomy_field_editions
    ADD CONSTRAINT taxonomy_field_editions_site_id_kind_group_key_fkey FOREIGN KEY (site_id, kind, group_key) REFERENCES taxonomy_field_groups(site_id, kind, group_key);

ALTER TABLE ONLY taxonomy_field_editions
    ADD CONSTRAINT taxonomy_field_editions_site_id_locale_term_id_fkey FOREIGN KEY (site_id, locale, term_id) REFERENCES taxonomy_localizations(site_id, locale, term_id);

ALTER TABLE ONLY taxonomy_field_editions
    ADD CONSTRAINT taxonomy_field_editions_site_id_term_id_kind_fkey FOREIGN KEY (site_id, term_id, kind) REFERENCES taxonomy_terms(site_id, term_id, kind);

ALTER TABLE ONLY taxonomy_localizations
    ADD CONSTRAINT taxonomy_localizations_site_id_term_id_kind_fkey FOREIGN KEY (site_id, term_id, kind) REFERENCES taxonomy_terms(site_id, term_id, kind);

ALTER TABLE ONLY taxonomy_slug_claims
    ADD CONSTRAINT taxonomy_slug_claims_site_id_term_id_kind_fkey FOREIGN KEY (site_id, term_id, kind) REFERENCES taxonomy_terms(site_id, term_id, kind);

ALTER TABLE ONLY taxonomy_terms
    ADD CONSTRAINT taxonomy_term_parent_fk FOREIGN KEY (site_id, parent_id, kind) REFERENCES taxonomy_terms(site_id, term_id, kind);

ALTER TABLE ONLY term_assignments
    ADD CONSTRAINT term_assignments_content_id_revision_fkey FOREIGN KEY (content_id, revision) REFERENCES article_revisions(content_id, revision);

ALTER TABLE ONLY term_assignments
    ADD CONSTRAINT term_assignments_content_id_site_id_fkey FOREIGN KEY (content_id, site_id) REFERENCES content_items(content_id, site_id);

ALTER TABLE ONLY term_assignments
    ADD CONSTRAINT term_assignments_site_id_term_id_fkey FOREIGN KEY (site_id, term_id) REFERENCES taxonomy_terms(site_id, term_id);

ALTER TABLE ONLY translation_groups
    ADD CONSTRAINT translation_groups_type_id_site_id_fkey FOREIGN KEY (type_id, site_id) REFERENCES content_types(type_id, site_id);

ALTER TABLE ONLY type_provision_steps
    ADD CONSTRAINT type_provision_steps_type_id_fkey FOREIGN KEY (type_id) REFERENCES content_types(type_id);

ALTER TABLE ONLY type_schema_updates
    ADD CONSTRAINT type_schema_updates_type_id_base_version_fkey FOREIGN KEY (type_id, base_version) REFERENCES schema_versions(type_id, schema_version);

ALTER TABLE ONLY type_schema_updates
    ADD CONSTRAINT type_schema_updates_type_id_target_version_fkey FOREIGN KEY (type_id, target_version) REFERENCES schema_versions(type_id, schema_version);

ALTER TABLE ONLY user_field_editions
    ADD CONSTRAINT user_field_editions_site_id_group_key_fkey FOREIGN KEY (site_id, group_key) REFERENCES user_field_groups(site_id, group_key);

ALTER TABLE ONLY user_field_editions
    ADD CONSTRAINT user_field_editions_site_id_user_id_fkey FOREIGN KEY (site_id, user_id) REFERENCES site_users(site_id, user_id);

ALTER TABLE ONLY user_sessions
    ADD CONSTRAINT user_sessions_site_id_user_id_fkey FOREIGN KEY (site_id, user_id) REFERENCES site_users(site_id, user_id) ON DELETE CASCADE;

ALTER TABLE ONLY wordpress_event_feed_identities
    ADD CONSTRAINT wordpress_event_feed_identities_content_id_fkey FOREIGN KEY (content_id) REFERENCES wordpress_import_items(content_id);

ALTER TABLE ONLY wordpress_event_feed_identities
    ADD CONSTRAINT wordpress_event_feed_identities_content_id_site_id_fkey FOREIGN KEY (content_id, site_id) REFERENCES content_items(content_id, site_id);

ALTER TABLE ONLY wordpress_event_feed_identities
    ADD CONSTRAINT wordpress_event_feed_identities_site_id_host_id_fkey FOREIGN KEY (site_id, host_id) REFERENCES wordpress_event_feed_imports(site_id, host_id);

ALTER TABLE ONLY wordpress_event_feed_imports
    ADD CONSTRAINT wordpress_event_feed_imports_type_id_site_id_fkey FOREIGN KEY (type_id, site_id) REFERENCES content_types(type_id, site_id);

ALTER TABLE ONLY wordpress_feed_identities
    ADD CONSTRAINT wordpress_feed_identities_content_id_fkey FOREIGN KEY (content_id) REFERENCES wordpress_import_items(content_id);

ALTER TABLE ONLY wordpress_feed_identities
    ADD CONSTRAINT wordpress_feed_identities_content_id_site_id_fkey FOREIGN KEY (content_id, site_id) REFERENCES content_items(content_id, site_id);

ALTER TABLE ONLY wordpress_feed_identities
    ADD CONSTRAINT wordpress_feed_identities_site_id_host_id_fkey FOREIGN KEY (site_id, host_id) REFERENCES wordpress_feed_imports(site_id, host_id);

ALTER TABLE ONLY wordpress_feed_imports
    ADD CONSTRAINT wordpress_feed_imports_type_id_site_id_fkey FOREIGN KEY (type_id, site_id) REFERENCES content_types(type_id, site_id);

ALTER TABLE ONLY wordpress_import_items
    ADD CONSTRAINT wordpress_import_items_content_id_site_id_fkey FOREIGN KEY (content_id, site_id) REFERENCES content_items(content_id, site_id);

ALTER TABLE ONLY wordpress_import_items
    ADD CONSTRAINT wordpress_list_revision_fk FOREIGN KEY (content_id, list_revision) REFERENCES article_revisions(content_id, revision);

ALTER TABLE ONLY wordpress_revision_attribution
    ADD CONSTRAINT wordpress_revision_attribution_content_id_revision_fkey FOREIGN KEY (content_id, revision) REFERENCES article_revisions(content_id, revision) ON DELETE CASCADE;

INSERT INTO module_states (module_id, enabled) VALUES ('core.content', TRUE), ('library.resource-tools', TRUE);
