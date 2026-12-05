package storage

import (
	"context"
	"database/sql"
	"errors"
	"io"
	"strings"

	"github.com/golang-migrate/migrate/v4/database"
)

const legacyPublicationTupleMarker = "DROP FOREIGN KEY {{legacy_publication_tuple_fk}}"

type mysqlMigrationDriver struct {
	database.Driver
	db     *sql.DB
	ctx    context.Context
	engine Engine
}

func (d mysqlMigrationDriver) Run(reader io.Reader) error {
	raw, err := io.ReadAll(reader)
	if err != nil {
		return err
	}
	script := string(raw)
	if d.engine == MariaDB {
		for _, name := range []string{"site_api_key_history_operations", "site_api_key_exact_operation_ids", "site_api_key_history_events", "site_api_key_exact_event_operations", "site_api_key_event_actions"} {
			script = strings.ReplaceAll(script, "DROP CHECK "+name, "DROP CONSTRAINT "+name)
		}
	}
	for _, guard := range []struct{ marker, table, condition, problem string }{
		{"-- require_no_extended_personal_key_operations", "site_api_key_operations", "operation_id NOT IN ('article','save','history') OR semantic_version<>1", "retained exact operation permissions require a verified pre-update backup"},
		{"-- require_no_extended_personal_key_event_operations", "site_api_key_events", "operation_id NOT IN ('','article','save','history','unsupported')", "retained exact operation audit data require a verified pre-update backup"},
		{"-- require_no_personal_key_operation_event_actions", "site_api_key_events", "action IN ('operation_prepared','operation_committed')", "retained operation audit actions require a verified pre-update backup"},
	} {
		if strings.HasPrefix(script, guard.marker) {
			return d.runGuardedDDL(guard.table+" WRITE", "SELECT EXISTS(SELECT 1 FROM "+guard.table+" WHERE "+guard.condition+")", strings.TrimSpace(strings.TrimPrefix(script, guard.marker)), guard.problem)
		}
	}
	if strings.HasPrefix(script, "-- require_no_remote_mcp_site_pending") {
		return d.runGuardedDDL("remote_mcp_pending_operations WRITE, remote_mcp_pending READ", "SELECT EXISTS(SELECT 1 FROM remote_mcp_pending_operations) OR EXISTS(SELECT 1 FROM remote_mcp_pending WHERE requested_scopes LIKE '%admin:%')", strings.TrimSpace(strings.TrimPrefix(script, "-- require_no_remote_mcp_site_pending")), "retained site operation requests require a verified pre-update backup")
	}
	for _, table := range []string{"remote_mcp_site_grants", "remote_mcp_site_grant_operations"} {
		marker := "-- require_empty_" + table
		if strings.HasPrefix(script, marker) {
			return d.dropEmptyManagedTable(table, "retained site operation grants require a verified pre-update backup")
		}
	}

	for _, owned := range []struct{ marker, table string }{
		{"{{legacy_personal_key_operations}}", "site_api_key_operations"},
		{"{{legacy_personal_key_events}}", "site_api_key_events"},
	} {
		if strings.Contains(script, owned.marker) {
			name, err := personalKeyLegacyOperationConstraint(d.ctx, d.db, d.engine, owned.table)
			if err != nil {
				return err
			}
			removal := "DROP CHECK " + quoteMigrationIdentifier(name)
			if d.engine == MariaDB {
				removal, err = mariaPersonalKeyOperationRemoval(d.ctx, d.db, owned.table, name)
				if err != nil {
					return err
				}
			}
			script = strings.Replace(script, "DROP CHECK "+owned.marker, removal, 1)
		}
	}
	for _, owned := range []struct{ marker, table, constraint string }{
		{"-- require_no_personal_key_history_operations", "site_api_key_operations", "site_api_key_history_operations"},
		{"-- require_no_personal_key_history_events", "site_api_key_events", "site_api_key_history_events"},
	} {
		if strings.HasPrefix(script, owned.marker) {
			ddl := strings.TrimSpace(strings.TrimPrefix(script, owned.marker))
			if d.engine == MariaDB {
				ddl = strings.Replace(ddl, "DROP CHECK "+owned.constraint, "DROP CONSTRAINT "+owned.constraint, 1)
			}
			return d.runGuardedDDL(owned.table+" WRITE", "SELECT EXISTS(SELECT 1 FROM "+owned.table+" WHERE operation_id='history')", ddl, "retained history permission data requires a verified pre-update backup")
		}
	}
	if strings.HasPrefix(script, "-- require_no_remote_mcp_history") {
		ddl := strings.TrimSpace(strings.TrimPrefix(script, "-- require_no_remote_mcp_history"))
		if d.engine == MariaDB {
			ddl = strings.Replace(ddl, "DROP CHECK remote_mcp_history_scopes", "DROP CONSTRAINT remote_mcp_history_scopes", 1)
		}
		return d.runGuardedDDL("remote_mcp_grants WRITE, remote_mcp_pending WRITE", "SELECT EXISTS(SELECT 1 FROM remote_mcp_grants WHERE read_history OR grant_format=3) OR EXISTS(SELECT 1 FROM remote_mcp_pending WHERE requested_scopes LIKE '%article:history%')", ddl, "retained history OAuth authority requires a verified pre-update backup")
	}
	if d.engine == MariaDB && strings.HasPrefix(script, "ALTER TABLE remote_mcp_grants DROP CHECK remote_mcp_shared_scopes") {
		script = strings.Replace(script, "DROP CHECK remote_mcp_shared_scopes", "DROP CONSTRAINT remote_mcp_shared_scopes", 1)
	}

	for _, guard := range []struct{ marker, table, check, constraint, problem string }{
		{"-- require_no_repository_content_links", "content_promotion_links", "source_kind<>'site'", "content_promotion_source_kind", "retained repository content links require a verified pre-update backup"},
		{"-- require_no_repository_content_purges", "content_purges", "source_kind IS NOT NULL", "content_purge_repository_source", "retained repository content tombstones require a verified pre-update backup"},
	} {
		if strings.HasPrefix(script, guard.marker) {
			ddl := strings.TrimSpace(strings.TrimPrefix(script, guard.marker))
			if d.engine == MariaDB {
				ddl = strings.Replace(ddl, "DROP CHECK "+guard.constraint, "DROP CONSTRAINT "+guard.constraint, 1)
			}
			return d.runGuardedDDL(guard.table+" WRITE", "SELECT EXISTS(SELECT 1 FROM "+guard.table+" WHERE "+guard.check+")", ddl, guard.problem)
		}
	}
	if strings.HasPrefix(script, "-- require_no_remote_mcp_shared_scopes") {
		ddl := strings.TrimSpace(strings.TrimPrefix(script, "-- require_no_remote_mcp_shared_scopes"))
		if d.engine == MariaDB {
			ddl = strings.Replace(ddl, "DROP CHECK remote_mcp_shared_scopes", "DROP CONSTRAINT remote_mcp_shared_scopes", 1)
		}
		return d.runGuardedDDL("remote_mcp_grants WRITE, remote_mcp_pending WRITE", "SELECT EXISTS(SELECT 1 FROM remote_mcp_grants WHERE grant_format<>1 OR full_read OR save_draft) OR EXISTS(SELECT 1 FROM remote_mcp_pending WHERE requested_scopes LIKE '%article:full-read%' OR requested_scopes LIKE '%article:save%')", ddl, "retained shared article OAuth authority requires a verified pre-update backup")
	}
	const fieldRowSearch = "-- require_no_field_row_search"
	if strings.HasPrefix(script, fieldRowSearch) {
		return d.runGuardedDDL("content_search_documents WRITE, schema_versions WRITE",
			`SELECT EXISTS (SELECT 1 FROM content_search_documents WHERE field_policy_version<>0)
				OR EXISTS (SELECT 1 FROM schema_versions WHERE JSON_CONTAINS(definition,'[{"searchable":true}]'))`,
			strings.TrimSpace(strings.TrimPrefix(script, fieldRowSearch)), "retained field-row search requires a verified pre-update backup")
	}
	const colorFields = "-- require_no_color_fields"
	if strings.HasPrefix(script, colorFields) {
		return d.runGuardedDDL("schema_versions WRITE, site_option_pages WRITE, taxonomy_field_groups WRITE, user_field_groups WRITE", colorFieldGuard,
			strings.TrimSpace(strings.TrimPrefix(script, colorFields)), "retained color fields require a verified pre-update backup")
	}
	const fieldRows = "-- require_no_native_field_row_blocks"
	if strings.HasPrefix(script, fieldRows) {
		return d.runGuardedDDL("article_revisions WRITE, content_promotion_links WRITE, content_syndication_updates WRITE",
			nativeFieldRowGuard, strings.TrimSpace(strings.TrimPrefix(script, fieldRows)),
			"retained native field-row blocks require a verified pre-update backup")
	}
	if strings.HasPrefix(script, "-- require_no_sticky_revisions") {
		// The previous binary rejects even an explicit false member in a
		// native body. Check unpublished and historical revisions as well.
		var used bool
		err := d.db.QueryRowContext(d.ctx, `SELECT EXISTS (SELECT 1 FROM article_revisions WHERE CASE WHEN JSON_VALID(body) THEN
			BINARY JSON_UNQUOTE(JSON_EXTRACT(body,'$.format'))=BINARY 'pressprout.blocks'
			AND JSON_CONTAINS_PATH(body,'one','$.sticky') ELSE FALSE END)`).Scan(&used)
		if err != nil {
			return err
		}
		if used {
			return errors.New("retained sticky post settings require a verified pre-update backup")
		}
	}
	if strings.HasPrefix(script, "-- require_no_native_excerpts") {
		// The earlier binary's closed document schema rejects a native body
		// carrying this member, even in a retained unpublished revision.
		var used bool
		err := d.db.QueryRowContext(d.ctx, `SELECT EXISTS (SELECT 1 FROM article_revisions WHERE
			CASE WHEN JSON_VALID(body) THEN BINARY JSON_UNQUOTE(JSON_EXTRACT(body,'$.format'))=BINARY 'pressprout.blocks'
			AND JSON_CONTAINS_PATH(body,'one','$.excerpt') ELSE FALSE END)`).Scan(&used)
		if err != nil {
			return err
		}
		if used {
			return errors.New("retained article excerpts require a verified pre-update backup")
		}
	}
	if strings.HasPrefix(script, "-- require_no_native_lists") {
		// Older binaries cannot read documents carrying the list registry.
		// Check historical drafts too, including ones created outside an import.
		var used bool
		err := d.db.QueryRowContext(d.ctx, `SELECT EXISTS (SELECT 1 FROM wordpress_import_items WHERE convert_lists)
			OR EXISTS (SELECT 1 FROM article_revisions WHERE CASE WHEN JSON_VALID(body) THEN
				BINARY JSON_UNQUOTE(JSON_EXTRACT(body,'$.format'))=BINARY 'pressprout.blocks'
				AND JSON_CONTAINS_PATH(body,'one','$.list_blocks') ELSE FALSE END)`).Scan(&used)
		if err != nil {
			return err
		}
		if used {
			return errors.New("retained native lists require a verified pre-update backup")
		}
	}
	if strings.HasPrefix(script, "-- require_no_mail_reconciliations") {
		var used bool
		if err := d.db.QueryRowContext(d.ctx, "SELECT EXISTS (SELECT 1 FROM mail_reconciliations)").Scan(&used); err != nil {
			return err
		}
		if used {
			return errors.New("retained mail reconciliations require a verified pre-update backup")
		}
	}
	if strings.HasPrefix(script, "-- require_no_mail_connection_keys") {
		var used bool
		if err := d.db.QueryRowContext(d.ctx, "SELECT EXISTS (SELECT 1 FROM mail_attempts WHERE connection_key IS NOT NULL)").Scan(&used); err != nil {
			return err
		}
		if used {
			return errors.New("retained SMTP connection aliases require a verified pre-update backup")
		}
	}
	if strings.HasPrefix(script, "-- require_no_ordered_article_fields") {
		// Keep the v98 down migration to one atomic DDL statement on both
		// InnoDB engines. Its preflight runs under the same migration lock.
		var used bool
		err := d.db.QueryRowContext(d.ctx, `SELECT EXISTS (SELECT 1 FROM schema_versions
			WHERE JSON_CONTAINS(definition, '{"reference_list":true}'))`).Scan(&used)
		if err != nil {
			return err
		}
		if used {
			return errors.New("retained ordered article fields require a verified pre-update backup")
		}
	}
	if strings.HasPrefix(script, "-- require_no_image_galleries") {
		var used bool
		err := d.db.QueryRowContext(d.ctx, `SELECT EXISTS (SELECT 1 FROM schema_versions
			WHERE JSON_CONTAINS(definition, '{"reference_list":true,"reference_editor":"image"}'))`).Scan(&used)
		if err != nil {
			return err
		}
		if used {
			return errors.New("retained image gallery fields require a verified pre-update backup")
		}
	}
	if strings.HasPrefix(script, "-- require_no_navigation_term_targets") {
		var used bool
		if err := d.db.QueryRowContext(d.ctx, "SELECT EXISTS (SELECT 1 FROM navigation_menu_term_targets)").Scan(&used); err != nil {
			return err
		}
		if used {
			return errors.New("term-linked navigation menus require a verified pre-update backup")
		}
	}
	if strings.HasPrefix(script, "-- require_no_taxonomy_aliases") {
		var used bool
		err := d.db.QueryRowContext(d.ctx, `SELECT EXISTS (
			SELECT 1 FROM taxonomy_slug_claims c
			LEFT JOIN taxonomy_localizations l
				ON l.site_id=c.site_id AND l.locale=c.locale AND l.term_id=c.term_id AND l.normalized_slug=c.normalized_slug
			WHERE l.term_id IS NULL)`).Scan(&used)
		if err != nil {
			return err
		}
		if used {
			return errors.New("retained taxonomy aliases require a verified pre-update backup")
		}
	}
	if strings.HasPrefix(script, "-- require_no_wordpress_revision_attribution") {
		var used bool
		if err := d.db.QueryRowContext(d.ctx, "SELECT EXISTS (SELECT 1 FROM wordpress_revision_attribution)").Scan(&used); err != nil {
			return err
		}
		if used {
			return errors.New("retained WordPress revision attribution requires a verified pre-update backup")
		}
	}
	if strings.HasPrefix(script, "-- require_no_wordpress_publication_update_times") {
		var used bool
		if err := d.db.QueryRowContext(d.ctx, "SELECT EXISTS (SELECT 1 FROM published_items WHERE updated_at<>published_at)").Scan(&used); err != nil {
			return err
		}
		if used {
			return errors.New("retained WordPress publication update times require a verified pre-update backup")
		}
	}
	if strings.HasPrefix(script, "-- require_no_module_overrides") {
		var used bool
		err := d.db.QueryRowContext(d.ctx, "SELECT EXISTS (SELECT 1 FROM article_revisions WHERE module_overrides IS NOT NULL)").Scan(&used)
		if err != nil {
			return err
		}
		if used {
			return errors.New("retained module overrides require a verified pre-update backup")
		}
	}
	// The complete downgrade checks every discussion table before narrowing
	// roles. An interrupted upgrade can also roll back at any individual DDL
	// boundary. At those versions only the table about to be removed exists
	// for certain, so its own migration checks it independently.
	marker, _, _ := strings.Cut(script, "\n")
	switch strings.TrimSpace(marker) {
	case "-- require_empty_documentation_import_releases":
		return d.dropEmptyManagedTable("documentation_import_releases", "retained documentation imports require a verified pre-update backup")
	case "-- require_empty_documentation_import_editions":
		return d.dropEmptyManagedTable("documentation_import_editions", "retained documentation imports require a verified pre-update backup")
	case "-- require_empty_documentation_import_receipts":
		return d.dropEmptyManagedTable("documentation_import_receipts", "retained documentation imports require a verified pre-update backup")
	case "-- discard_excerpt_search_projections":
		// Clear incompatible postings and v178 readiness together before the
		// atomic ALTER. Repeating this step after an interrupted down is safe.
		if err := d.discardExcerptSearchProjections(); err != nil {
			return err
		}
	case "-- require_empty_site_user_recovery":
		return d.dropEmptyManagedTable("site_user_recovery", "retained site recovery contacts require a verified pre-update backup")
	case "-- require_empty_federated_identities":
		return d.dropEmptyManagedTable("federated_identities", "federated identities require a verified pre-update backup")
	case "-- require_empty_image_descriptions":
		return d.dropEmptyManagedTable("image_descriptions", "retained image descriptions require a verified pre-update backup")
	case "-- require_no_authored_image_descriptions":
		return d.dropGuardedManagedTable("image_description_terms", "image_descriptions", " WHERE OCTET_LENGTH(description)>0",
			"retained image descriptions require a verified pre-update backup")
	case "-- require_empty_article_password_policies":
		return d.dropEmptyManagedTable("article_password_policies", "retained article password policies require a verified pre-update backup")
	case "-- replace_editorial_mcp_scope":
		return d.addEditorialMCPArtwork(script)
	case "-- require_no_editorial_mcp_artwork":
		return d.removeEditorialMCPArtwork(script)
	case "-- require_empty_editorial_mcp_connections":
		return d.dropEmptyManagedTable("editorial_mcp_connections", "retained editorial MCP connections require a verified pre-update backup")
	case "-- require_empty_editorial_writing_guides":
		return d.dropEmptyManagedTable("editorial_writing_guides", "retained editorial writing guides require a verified pre-update backup")
	case "-- require_empty_site_user_grant_changes":
		return d.dropEmptyManagedTable("site_user_grant_changes", "retained site user grant changes require a verified pre-update backup")
	case "-- require_empty_image_jobs":
		return d.dropEmptyManagedTable("image_jobs", "retained image jobs require a verified pre-update backup")
	case "-- require_empty_image_job_daily_limits":
		return d.dropEmptyManagedTable("image_job_daily_limits", "retained image job budgets require a verified pre-update backup")
	case "-- require_no_editorial_campaigns":
		var used bool
		if err := d.db.QueryRowContext(d.ctx, "SELECT EXISTS (SELECT 1 FROM editorial_campaigns)").Scan(&used); err != nil {
			return err
		}
		if used {
			return errors.New("retained editorial campaigns require a verified pre-update backup")
		}
	case "-- require_empty_media_rights":
		return d.dropEmptyManagedTable("media_rights", "retained media rights require a verified pre-update backup")
	case "-- require_empty_content_quality_findings":
		return d.dropEmptyManagedTable("content_quality_findings", "retained content quality findings require a verified pre-update backup")
	case "-- require_empty_article_quality_policies":
		return d.dropEmptyManagedTable("article_quality_policies", "retained editorial deadlines or translation baselines require a verified pre-update backup")
	case "-- require_empty_article_seo_focus":
		return d.dropEmptyManagedTable("article_seo_focus", "retained editorial keyphrase settings require a verified pre-update backup")
	case "-- require_legacy_seo_focus":
		return d.guardedDDL("article_seo_focus WRITE", `article_seo_focus WHERE related IS NOT NULL OR EXISTS (
			SELECT 1 FROM JSON_TABLE(phrases, '$[*]' COLUMNS (phrase VARCHAR(256) CHARACTER SET utf8mb4 PATH '$')) AS target
			WHERE OCTET_LENGTH(phrase)>128)`,
			strings.TrimSpace(strings.TrimPrefix(script, marker)), "retained SEO focus groups or long phrases require a verified pre-update backup")
	case "-- require_no_wordpress_import_seo_focus":
		return d.guardedDDL("wordpress_import_items WRITE", "wordpress_import_items WHERE seo_focus_version IS NOT NULL",
			strings.TrimSpace(strings.TrimPrefix(script, marker)), "retained WordPress SEO focus checkpoints require a verified pre-update backup")
	case "-- require_no_download_terms_pointer":
		return d.guardedDDL("download_packages WRITE", "download_packages WHERE terms_version<>0 OR terms_required",
			strings.TrimSpace(strings.TrimPrefix(script, marker)), "retained download terms require a verified pre-update backup")
	case "-- require_no_download_packages_transfer_limits":
		return d.guardedDDL("download_packages WRITE", "download_packages WHERE download_limit<>0",
			strings.TrimSpace(strings.TrimPrefix(script, marker)), "retained download transfer limits require a verified pre-update backup")
	case "-- require_empty_download_account_limits":
		return d.guardedDDL("download_packages WRITE", "download_packages WHERE account_download_limit<>0",
			strings.TrimSpace(strings.TrimPrefix(script, marker)), "retained account download quota data requires a verified pre-update backup")
	case "-- require_no_taxonomy_parents":
		return d.guardedDDL("taxonomy_terms WRITE", "taxonomy_terms WHERE parent_id IS NOT NULL",
			strings.TrimSpace(strings.TrimPrefix(script, marker)), "retained category hierarchy requires a verified pre-update backup")
	case "-- require_no_taxonomy_descriptions":
		return d.guardedDDL("taxonomy_localizations WRITE", "taxonomy_localizations WHERE description<>''",
			strings.TrimSpace(strings.TrimPrefix(script, marker)), "retained term descriptions require a verified pre-update backup")
	case "-- require_empty_download_grant_accounts":
		return d.guardedDDL("download_grants WRITE", "download_grants WHERE account_id IS NOT NULL",
			strings.TrimSpace(strings.TrimPrefix(script, marker)), "retained account download quota data requires a verified pre-update backup")
	case "-- require_empty_download_account_usage":
		return d.dropEmptyManagedTable("download_account_usage", "retained account download quota data requires a verified pre-update backup")
	case "-- require_empty_download_package_passwords":
		return d.dropEmptyManagedTable("download_package_passwords", "retained download package password policies require a verified pre-update backup")
	case "-- require_no_download_grants_transfer_limits":
		return d.guardedDDL("download_grants WRITE", "download_grants WHERE download_limit<>0 OR downloads_used<>0",
			strings.TrimSpace(strings.TrimPrefix(script, marker)), "retained download transfer limits require a verified pre-update backup")
	case "-- require_empty_download_package_terms":
		return d.dropEmptyManagedTable("download_package_terms", "retained download terms require a verified pre-update backup")
	case "-- require_empty_download_terms_acceptances":
		return d.dropEmptyManagedTable("download_terms_acceptances", "retained download terms receipts require a verified pre-update backup")
	case "-- require_uninstalled_site":
		return d.dropEmptyManagedTable("site_installation", "installed site identity requires a verified pre-update backup")
	case "-- require_empty_reading_settings":
		return d.dropEmptyManagedTable("reading_settings", "saved reading settings require a verified pre-update backup")
	case "-- require_empty_reading_posts_pages":
		return d.dropEmptyManagedTable("reading_posts_pages", "saved posts pages require a verified pre-update backup")
	case "-- require_empty_reading_site_profiles":
		return d.dropEmptyManagedTable("reading_site_profiles", "saved site profiles require a verified pre-update backup")
	case "-- require_empty_news_publication_dates":
		return d.dropEmptyManagedTable("news_publication_dates", "retained news publication dates require a verified pre-update backup")
	case "-- require_empty_pattern_redirects":
		return d.dropEmptyManagedTable("pattern_redirects", "retained pattern redirect versions require a verified pre-update backup")
	case "-- require_empty_pattern_redirect_withdrawals":
		return d.dropEmptyManagedTable("pattern_redirect_withdrawals", "retained pattern redirect withdrawals require a verified pre-update backup")
	case "-- require_empty_network_directory":
		return d.dropEmptyManagedTable("network_directory", "network directory settings require a verified pre-update backup")
	case "-- require_empty_site_option_pages":
		return d.dropEmptyManagedTable("site_option_pages", "retained site option pages or editions require a verified pre-update backup")
	case "-- require_empty_mail_failure_alerts":
		return d.dropEmptyManagedTable("mail_failure_alerts", "retained mail failure alerts require a verified pre-update backup")
	case "-- require_empty_site_option_editions":
		return d.dropEmptyManagedTable("site_option_editions", "retained site option pages or editions require a verified pre-update backup")
	case "-- require_empty_taxonomy_field_groups":
		return d.dropEmptyManagedTable("taxonomy_field_groups", "retained taxonomy fields require a verified pre-update backup")
	case "-- require_empty_taxonomy_field_editions":
		return d.dropEmptyManagedTable("taxonomy_field_editions", "retained taxonomy fields require a verified pre-update backup")
	case "-- require_empty_user_field_groups":
		return d.dropEmptyManagedTable("user_field_groups", "retained user fields require a verified pre-update backup")
	case "-- require_empty_form_notification_actions":
		return d.dropEmptyManagedTable("form_notification_actions", "retained form notification actions require a verified pre-update backup")
	case "-- require_empty_user_field_editions":
		return d.dropEmptyManagedTable("user_field_editions", "retained user fields require a verified pre-update backup")
	case "-- require_empty_network_sites":
		return d.dropEmptyManagedTable("network_sites", "network directory settings require a verified pre-update backup")
	case "-- require_empty_network_site_origins":
		return d.dropEmptyManagedTable("network_site_origins", "network directory settings require a verified pre-update backup")
	case "-- require_empty_network_provisions":
		return d.dropEmptyManagedTable("network_provisions", "network provisioning records require a verified pre-update backup")
	case "-- require_default_posts_per_page":
		return d.dropDefaultPostsPageSize()
	case "-- require_default_reading_feed_settings":
		return d.guardedDDL("reading_settings WRITE",
			"reading_settings WHERE feed_items<>20 OR feed_content<>'links' OR OCTET_LENGTH(feed_content)<>5",
			"ALTER TABLE reading_settings DROP COLUMN feed_items, DROP COLUMN feed_content",
			"saved feed preferences require a verified pre-update backup")
	case "-- require_empty_wordpress_feed_imports":
		return d.dropEmptyManagedTable("wordpress_feed_imports", "retained WordPress feed bindings require a verified pre-update backup")
	case "-- require_empty_wordpress_event_feed_imports":
		return d.dropEmptyManagedTable("wordpress_event_feed_imports", "retained WordPress Event feed data requires a verified pre-update backup")
	case "-- require_empty_wordpress_event_feed_identities":
		return d.dropEmptyManagedTable("wordpress_event_feed_identities", "retained WordPress Event feed data requires a verified pre-update backup")
	case "-- require_empty_site_user_recovery_codes":
		return d.dropEmptyManagedTable("site_user_recovery_codes", "reset the authenticators that have recovery codes before downgrading")
	case "-- require_empty_page_tree":
		return d.dropEmptyManagedTable("page_tree", "retained page tree positions require a verified pre-update backup")
	case "-- require_empty_site_sections":
		return d.dropEmptyManagedTable("site_sections", "retained site sections require a verified pre-update backup")
	case "-- require_empty_site_section_types":
		return d.dropEmptyManagedTable("site_section_types", "retained site section types require a verified pre-update backup")
	case "-- require_empty_site_user_totp":
		return d.dropEmptyManagedTable("site_user_totp", "disable enrolled TOTP factors before downgrading")
	case "-- require_empty_media_texts":
		return d.dropEmptyManagedTable("media_texts", "retained media alt text and captions require a verified pre-update backup")
	case "-- require_no_navigation_menu_names":
		// An earlier release would reuse the audit versions of a deleted menu's key. LOCK TABLES
		// needs one lock per name a statement uses, so the second reference has its own alias.
		return d.runGuardedDDL("navigation_menus WRITE, navigation_menus AS live READ, navigation_menu_audit AS audit READ",
			`SELECT EXISTS (SELECT 1 FROM navigation_menus WHERE name<>'') OR EXISTS (SELECT 1 FROM navigation_menu_audit AS audit
				WHERE JSON_TYPE(audit.definition)='NULL' AND NOT EXISTS (SELECT 1 FROM navigation_menus AS live
					WHERE live.site_id=audit.site_id AND live.locale=audit.locale AND live.menu_key=audit.menu_key))`,
			strings.TrimSpace(strings.TrimPrefix(script, marker)), "retained navigation menu names or deleted menus require a verified pre-update backup")
	case "-- require_empty_navigation_locations":
		return d.dropEmptyManagedTable("navigation_locations", "retained navigation menu locations require a verified pre-update backup")
	case "-- require_empty_content_type_settings":
		return d.dropEmptyManagedTable("content_type_settings", "retained content type settings require a verified pre-update backup")
	case "-- require_no_field_groups":
		return d.runGuardedDDL("schema_versions WRITE, site_option_pages WRITE, taxonomy_field_groups WRITE, user_field_groups WRITE", fieldGroupsGuard,
			strings.TrimSpace(strings.TrimPrefix(script, marker)), "retained field groups or field instructions require a verified pre-update backup")
	case "-- require_empty_site_user_preferences":
		return d.dropEmptyManagedTable("site_user_preferences", "retained user editor preferences require a verified pre-update backup")
	case "-- require_empty_site_general_settings":
		return d.dropEmptyManagedTable("site_general_settings", "retained general settings require a verified pre-update backup")
	case "-- require_no_consent_vendor_settings":
		return d.runGuardedDDL("consent_settings WRITE, consent_policies READ", `SELECT EXISTS (SELECT 1 FROM consent_settings WHERE vendors_json IS NOT NULL OR services_json LIKE '%"tag_id"%') OR EXISTS (SELECT 1 FROM consent_policies WHERE JSON_EXTRACT(policy_json,'$.vendors') IS NOT NULL OR policy_json LIKE '%"tag_id"%')`, "ALTER TABLE consent_settings DROP COLUMN vendors_json", "retained consent vendor settings require a verified pre-update backup")
	case "-- require_no_consent_regional_policy":
		return d.runGuardedDDL("consent_settings WRITE, consent_policies READ", `SELECT EXISTS (SELECT 1 FROM consent_settings WHERE regional_policy_json IS NOT NULL) OR EXISTS (SELECT 1 FROM consent_policies WHERE JSON_EXTRACT(policy_json,'$.regional') IS NOT NULL)`, "ALTER TABLE consent_settings DROP COLUMN regional_policy_json", "retained regional consent policy requires a verified pre-update backup")
	case "-- require_empty_consent_settings":
		return d.dropEmptyManagedTable("consent_settings", "retained consent data requires a verified pre-update backup")
	case "-- require_empty_consent_policies":
		return d.dropEmptyManagedTable("consent_policies", "retained consent data requires a verified pre-update backup")
	case "-- require_empty_consent_receipts":
		return d.dropEmptyManagedTable("consent_receipts", "retained consent data requires a verified pre-update backup")
	case "-- require_empty_measurement_settings":
		return d.dropEmptyManagedTable("measurement_settings", "retained measurement settings require a verified pre-update backup")
	case "-- require_empty_search_settings":
		return d.dropEmptyManagedTable("search_settings", "retained search settings require a verified pre-update backup")
	case "-- require_empty_import_jobs":
		return d.dropEmptyManagedTable("import_jobs", "retained import jobs require a verified pre-update backup")
	case "-- require_empty_content_type_archives":
		return d.dropEmptyManagedTable("content_type_archives", "retained content type archive addresses require a verified pre-update backup")
	case "-- require_empty_content_type_archive_redirects":
		return d.dropEmptyManagedTable("content_type_archive_redirects", "retained content type archive redirects require a verified pre-update backup")
	case "-- require_empty_mail_templates":
		return d.dropEmptyManagedTable("mail_templates", "retained mail templates require a verified pre-update backup")
	case "-- require_empty_security_ip_rules":
		return d.dropEmptyManagedTable("security_ip_rules", "retained IP allow and block lists require a verified pre-update backup")
	case "-- require_empty_sign_in_policies":
		return d.dropEmptyManagedTable("sign_in_policies", "retained sign-in limits require a verified pre-update backup")
	case "-- require_empty_content_purges":
		return d.dropEmptyManagedTable("content_purges", "retained purge records require a verified pre-update backup")
	case "-- require_empty_site_seo_noindex_types":
		return d.dropEmptyManagedTable("site_seo_noindex_types", "content types kept out of search require a verified pre-update backup")
	case "-- require_empty_analytics_settings":
		return d.dropEmptyManagedTable("analytics_settings", "retained analytics settings require a verified pre-update backup")
	case "-- require_empty_analytics_days":
		return d.dropEmptyManagedTable("analytics_days", "retained analytics daily statistics require a verified pre-update backup")
	case "-- require_empty_analytics_article_days":
		return d.dropEmptyManagedTable("analytics_article_days", "retained analytics article statistics require a verified pre-update backup")
	case "-- require_empty_analytics_referrer_days":
		return d.dropEmptyManagedTable("analytics_referrer_days", "retained analytics referrer statistics require a verified pre-update backup")
	case "-- require_empty_analytics_search_days":
		return d.dropEmptyManagedTable("analytics_search_days", "retained analytics search statistics require a verified pre-update backup")
	case "-- require_no_theme_activation_times":
		return d.runGuardedDDL("theme_activations WRITE", "SELECT EXISTS (SELECT 1 FROM theme_activations WHERE activated_at IS NOT NULL)",
			strings.TrimSpace(strings.TrimPrefix(script, marker)), "retained theme activation times require a verified pre-update backup")
	case "-- require_no_wordpress_feed_capture":
		return d.dropGuardedManagedTable("wordpress_feed_identities", "wordpress_feed_imports", "",
			"retained WordPress feed identities require a verified pre-update backup")
	case "-- require_no_wordpress_feed_membership":
		return d.guardedDDL("wordpress_feed_imports WRITE, published_items WRITE", "wordpress_feed_imports",
			strings.TrimSpace(strings.TrimPrefix(script, marker)), "retained WordPress feed identities require a verified pre-update backup")
	case "-- require_no_form_receipt_review":
		return d.guardedDDL("form_submissions WRITE, content_items READ",
			"form_submissions WHERE submission_locale<>'' OR promoted_content_id IS NOT NULL",
			strings.TrimSpace(strings.TrimPrefix(script, marker)), "retained contribution receipt review data requires a verified pre-update backup")
	case "-- require_no_form_review_roles":
		// MariaDB can replace an inline CHECK without revalidating existing
		// values. Hold the role table through the preflight and the ALTER.
		return d.guardedDDL("site_roles WRITE", "site_roles WHERE capabilities>=64",
			strings.TrimSpace(strings.TrimPrefix(script, marker)), "configured submission-review grants require a verified pre-update backup")
	case "-- require_no_reading_only_roles":
		return d.guardedDDL("site_roles WRITE", "site_roles WHERE capabilities IN (1,5)",
			strings.TrimSpace(strings.TrimPrefix(script, marker)), "give custom roles that only read or preview drafts an editing, publishing or other capability, or remove them, before upgrading")
	case "-- require_no_area_only_roles":
		return d.guardedDDL("site_roles WRITE", "site_roles WHERE (capabilities & 7736)<>0 OR (capabilities & 3)=2",
			strings.TrimSpace(strings.TrimPrefix(script, marker)), "remove the media, menus, taxonomy, analytics, downloads, users, settings and SEO-only capabilities from custom roles before downgrading")
	case "-- require_no_theme_design_roles":
		return d.guardedDDL("site_roles WRITE", "site_roles WHERE capabilities>=128",
			strings.TrimSpace(strings.TrimPrefix(script, marker)), "configured theme design grants require a verified pre-update backup")
	case "-- require_no_flexible_previews":
		return d.guardedDDL("preview_grants WRITE", "preview_grants WHERE flexible_row_id IS NOT NULL",
			strings.TrimSpace(strings.TrimPrefix(script, marker)), "revoke flexible row preview grants before downgrading")
	case "-- require_no_preview_site_profiles":
		return d.guardedDDL("preview_grants WRITE", "preview_grants WHERE OCTET_LENGTH(site_title)>0 OR OCTET_LENGTH(tagline)>0",
			strings.TrimSpace(strings.TrimPrefix(script, marker)), "revoke branded preview grants before downgrading")
	case "-- require_no_active_personal_keys":
		return d.guardedDDL("site_api_keys WRITE, site_api_key_operations WRITE", "site_api_keys WHERE revoked_at IS NULL",
			strings.TrimSpace(strings.TrimPrefix(script, marker)), "revoke active personal integration keys before upgrading")
	case "-- require_no_active_personal_key_capabilities":
		return d.guardedDDL("site_api_keys WRITE", "site_api_keys WHERE revoked_at IS NULL",
			strings.TrimSpace(strings.TrimPrefix(script, marker)), "revoke active personal integration keys before downgrading")
	case "-- require_no_article_grants":
		return d.guardedDDL("site_users WRITE", "site_users WHERE object_id IS NOT NULL",
			strings.TrimSpace(strings.TrimPrefix(script, marker)), "change article grants to site or language grants before upgrading")
	case "-- require_no_field_edit_roles":
		return d.guardedDDL("schema_versions WRITE", "schema_versions WHERE has_editorial_field_roles",
			strings.TrimSpace(strings.TrimPrefix(script, marker)), "remove field edit roles from content types before upgrading")
	case "-- require_no_editorial_field_roles":
		return d.guardedDDL("schema_versions WRITE", "schema_versions WHERE has_editorial_field_roles",
			strings.TrimSpace(strings.TrimPrefix(script, marker)), "retained editorial field policies require a verified pre-update backup")
	case "-- require_empty_site_api_key_admission":
		return d.dropEmptyManagedTable("site_api_key_admission", "retained integration key admission history requires a verified pre-update backup")
	case "-- require_empty_site_api_keys":
		return d.dropEmptyManagedTable("site_api_keys", "retained personal integration keys require a verified pre-update backup")
	case "-- require_empty_site_api_key_operations":
		return d.dropEmptyManagedTable("site_api_key_operations", "retained integration key permissions require a verified pre-update backup")
	case "-- require_empty_site_api_key_events":
		return d.dropEmptyManagedTable("site_api_key_events", "retained integration key events require a verified pre-update backup")
	case "-- require_empty_site_account_audit":
		return d.dropEmptyManagedTable("site_account_audit", "retained account audit entries require a verified pre-update backup")
	case "-- require_no_first_grant_history":
		return d.guardedDDL("site_user_grant_changes WRITE", "site_user_grant_changes WHERE version=1",
			strings.TrimSpace(strings.TrimPrefix(script, marker)), "retained first grant history requires a verified pre-update backup")
	case "-- require_no_agent_roles":
		return d.guardedDDL("site_roles WRITE", "site_roles WHERE capabilities>=8192",
			strings.TrimSpace(strings.TrimPrefix(script, marker)), "remove the agents capability from custom roles before downgrading")
	case "-- require_empty_agent_settings":
		return d.dropEmptyManagedTable("agent_settings", "retained agent settings require a verified pre-update backup")
	case "-- require_empty_agent_connections":
		return d.dropEmptyManagedTable("agent_connections", "retained agent connections require a verified pre-update backup")
	case "-- require_empty_agent_refresh_tokens":
		return d.dropEmptyManagedTable("agent_refresh_tokens", "retained agent connections require a verified pre-update backup")
	case "-- require_empty_agent_requests":
		return d.dropEmptyManagedTable("agent_requests", "retained agent requests require a verified pre-update backup")
	case "-- require_no_agent_revisions":
		return d.guardedDDL("article_revisions WRITE", "article_revisions WHERE agent_name IS NOT NULL",
			strings.TrimSpace(strings.TrimPrefix(script, marker)), "retained agent attribution requires a verified pre-update backup")
	case "-- require_empty_remote_mcp_pending":
		return d.dropEmptyManagedTable("remote_mcp_pending", "retained remote MCP authorization requires a verified pre-update backup")
	case "-- require_empty_remote_mcp_grants":
		return d.dropEmptyManagedTable("remote_mcp_grants", "retained remote MCP authorization requires a verified pre-update backup")
	case "-- require_empty_postmark_events":
		return d.dropEmptyManagedTable("postmark_events", "retained Postmark events require a verified pre-update backup")
	case "-- require_empty_postmark_event_traces":
		return d.dropEmptyManagedTable("postmark_event_traces", "retained Postmark event traces require a verified pre-update backup")
	case "-- require_empty_postmark_event_sources":
		return d.dropEmptyManagedTable("postmark_event_sources", "retained Postmark event configuration requires a verified pre-update backup")
	case "-- require_no_postmark_attempt_bindings":
		return d.guardedDDL("mail_attempts WRITE", "mail_attempts WHERE postmark_generation IS NOT NULL",
			strings.TrimSpace(strings.TrimPrefix(script, marker)), "retained Postmark attempt bindings require a verified pre-update backup")
	case "-- require_no_sendgrid_receipts":
		return d.guardedDDL("mail_attempts WRITE", "mail_attempts WHERE provider='sendgrid'",
			strings.TrimSpace(strings.TrimPrefix(script, marker)), "retained SendGrid receipts require a verified pre-update backup")
	case "-- require_no_mailgun_receipts":
		return d.guardedDDL("mail_attempts WRITE", "mail_attempts WHERE provider='mailgun'",
			strings.TrimSpace(strings.TrimPrefix(script, marker)), "retained Mailgun receipts require a verified pre-update backup")
	case "-- require_no_mail_provider_receipts":
		return d.guardedDDL("mail_attempts WRITE", "mail_attempts WHERE provider_receipt IS NOT NULL",
			strings.TrimSpace(strings.TrimPrefix(script, marker)), "retained provider receipts require a verified pre-update backup")
	case "-- require_no_mail_recipient_digests":
		return d.guardedDDL("mail_intents WRITE", "mail_intents WHERE recipient_digest IS NOT NULL OR (state='failed' AND message_body<>'')",
			strings.TrimSpace(strings.TrimPrefix(script, marker)), "retained mail recipient digests and failed messages require a verified pre-update backup")
	case "-- require_empty_mail_routes":
		return d.dropEmptyManagedTable("mail_routes", "retained mail routes require a verified pre-update backup")
	case "-- require_empty_site_mail_settings":
		return d.dropEmptyManagedTable("site_mail_settings", "retained mail settings require a verified pre-update backup")
	case "-- require_empty_site_user_devices":
		return d.dropEmptyManagedTable("site_user_devices", "retained sign-in devices require a verified pre-update backup")
	case "-- require_empty_security_events":
		return d.dropEmptyManagedTable("security_events", "retained security events require a verified pre-update backup")
	case "-- require_empty_block_patterns":
		return d.dropEmptyManagedTable("block_patterns", "retained block patterns require a verified pre-update backup")
	case "-- require_no_temporary_ip_rules":
		return d.guardedDDL("security_ip_rules WRITE", "security_ip_rules WHERE expires_at IS NOT NULL",
			strings.TrimSpace(strings.TrimPrefix(script, marker)), "temporary IP blocks would become permanent: remove them or let them expire first")
	case "-- require_no_download_package_revisions":
		return d.guardedDDL("download_packages WRITE", "download_packages WHERE revision<>1",
			strings.TrimSpace(strings.TrimPrefix(script, marker)), "retained download package edits require a verified pre-update backup")
	case "-- require_no_download_version_notes":
		return d.guardedDDL("download_package_files WRITE", "download_package_files WHERE notes<>'' OR notes_revision<>0",
			strings.TrimSpace(strings.TrimPrefix(script, marker)), "retained download version notes require a verified pre-update backup")
	case "-- require_no_analytics_day_breakdown":
		return d.guardedDDL("analytics_days WRITE", "analytics_days WHERE listing_views<>0 OR search_views<>0 OR social_views<>0",
			strings.TrimSpace(strings.TrimPrefix(script, marker)), "retained analytics listing and referrer category statistics require a verified pre-update backup")
	case "-- require_empty_analytics_listing_days":
		return d.dropEmptyManagedTable("analytics_listing_days", "retained analytics listing statistics require a verified pre-update backup")
	case "-- require_no_analytics_not_found_monitor_setting":
		return d.guardedDDL("analytics_settings WRITE", "analytics_settings WHERE NOT not_found_monitor",
			strings.TrimSpace(strings.TrimPrefix(script, marker)), "a retained 404 monitor setting requires a verified pre-update backup")
	}
	if strings.TrimSpace(marker) == "-- require_no_publication_windows" {
		var used bool
		err := d.db.QueryRowContext(d.ctx, `SELECT EXISTS (
			SELECT 1 FROM publication_schedules WHERE action<>'publish' OR expected_public_revision<>0 OR expected_publication_generation<>0
				OR end_at IS NOT NULL OR window_started_at IS NOT NULL OR withdrawal_event_id IS NOT NULL
		)`).Scan(&used)
		if err != nil {
			return err
		}
		if used {
			return errors.New("retained publication windows require a verified pre-update backup")
		}
	}
	reviewTable := ""
	switch strings.TrimSpace(marker) {
	case "-- require_empty_editorial_reviews":
		reviewTable = "editorial_reviews"
	case "-- require_empty_editorial_review_comments":
		reviewTable = "editorial_review_comments"
	}
	promotionTable := ""
	switch strings.TrimSpace(marker) {
	case "-- require_empty_content_promotion_links":
		promotionTable = "content_promotion_links"
	case "-- require_empty_content_promotion_receipts":
		promotionTable = "content_promotion_receipts"
	case "-- require_empty_content_syndication_keys":
		promotionTable = "content_syndication_keys"
	case "-- require_empty_content_syndication_subscriptions":
		promotionTable = "content_syndication_subscriptions"
	case "-- require_empty_content_syndication_updates":
		promotionTable = "content_syndication_updates"
	}
	if promotionTable != "" {
		var used bool
		if err := d.db.QueryRowContext(d.ctx, "SELECT EXISTS (SELECT 1 FROM "+promotionTable+")").Scan(&used); err != nil {
			return err
		}
		if used {
			return errors.New("retained content promotion state requires a verified pre-update backup")
		}
	}
	if reviewTable != "" {
		var used bool
		if err := d.db.QueryRowContext(d.ctx, "SELECT EXISTS (SELECT 1 FROM "+reviewTable+")").Scan(&used); err != nil {
			return err
		}
		if used {
			return errors.New("retained editorial review data requires a verified pre-update backup")
		}
	}
	if strings.TrimSpace(marker) == "-- require_no_theme_activation_actors" {
		var used bool
		if err := d.db.QueryRowContext(d.ctx, "SELECT EXISTS (SELECT 1 FROM theme_activations WHERE actor_id IS NOT NULL)").Scan(&used); err != nil {
			return err
		}
		if used {
			return errors.New("retained theme activation attribution requires a verified pre-update backup")
		}
	}
	var discussionGuard string
	switch strings.TrimSpace(marker) {
	case "-- require_no_discussion":
		discussionGuard = `SELECT EXISTS (SELECT 1 FROM discussion_comments)
			OR EXISTS (SELECT 1 FROM discussion_policies)
			OR EXISTS (SELECT 1 FROM discussion_moderation_audit)
			OR EXISTS (SELECT 1 FROM site_roles WHERE capabilities>=16)`
	case "-- require_empty_discussion_comments":
		discussionGuard = "SELECT EXISTS (SELECT 1 FROM discussion_comments)"
	case "-- require_empty_discussion_policies":
		discussionGuard = "SELECT EXISTS (SELECT 1 FROM discussion_policies)"
	case "-- require_empty_discussion_moderation_audit":
		discussionGuard = "SELECT EXISTS (SELECT 1 FROM discussion_moderation_audit)"
	case "-- require_importable_discussion_policies":
		discussionGuard = "SELECT EXISTS (SELECT 1 FROM discussion_policies WHERE editorial_override OR version<>1)"
	case "-- require_empty_discussion_policy_audit":
		discussionGuard = "SELECT EXISTS (SELECT 1 FROM discussion_policy_audit)"
	case "-- require_empty_discussion_submission_receipts":
		discussionGuard = "SELECT EXISTS (SELECT 1 FROM discussion_submission_receipts)"
	case "-- require_no_visitor_discussion_state":
		discussionGuard = `SELECT EXISTS (SELECT 1 FROM discussion_submission_limits) OR EXISTS (SELECT 1 FROM discussion_submission_receipts)
			OR EXISTS (SELECT 1 FROM discussion_policy_audit) OR EXISTS (SELECT 1 FROM discussion_policies WHERE editorial_override OR version<>1)`
	}
	if discussionGuard != "" {
		var used bool
		err := d.db.QueryRowContext(d.ctx, discussionGuard).Scan(&used)
		if err != nil {
			return err
		}
		if used {
			return errors.New("retained discussion state requires a verified pre-update backup")
		}
	}
	if strings.Contains(script, legacyPublicationTupleMarker) {
		// v15 left this constraint unnamed. Server releases can generate
		// different names, and a native restore keeps the source name.
		// Resolve its definition under the migration lock before executing
		// the atomic ALTER, with the new FK and FK checks still in place.
		name, err := legacyPublicationTupleName(d.ctx, d.db)
		if err != nil {
			return err
		}
		script = strings.Replace(script, legacyPublicationTupleMarker, "DROP FOREIGN KEY "+quoteMigrationIdentifier(name), 1)
	}
	if strings.Contains(script, legacyRemoteMCPScopeMarker) {
		name, err := legacyRemoteMCPScopeName(d.ctx, d.db, d.engine)
		if err != nil {
			return err
		}
		drop := "DROP CHECK "
		if d.engine == MariaDB {
			drop = "DROP CONSTRAINT "
		}
		script = strings.Replace(script, legacyRemoteMCPScopeMarker, drop+quoteMigrationIdentifier(name), 1)
	}
	return d.Driver.Run(strings.NewReader(script))
}

func (d mysqlMigrationDriver) discardExcerptSearchProjections() error {
	tx, err := d.db.BeginTx(d.ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	_, err = tx.ExecContext(d.ctx, `DELETE FROM storage_upgrades WHERE upgrade_key=? OR upgrade_key LIKE ?
		OR (upgrade_key=? AND EXISTS (SELECT 1 FROM content_search_documents WHERE excerpt_indexed))`,
		searchExcerptUpgradeKey, searchExcerptCheckpointPrefix+"%", searchUpgradeKey)
	if err != nil {
		return err
	}
	if _, err := tx.ExecContext(d.ctx, "DELETE FROM content_search_documents WHERE excerpt_indexed"); err != nil {
		return err
	}
	return tx.Commit()
}

func (d mysqlMigrationDriver) dropEmptyManagedTable(table, message string) error {
	return d.dropGuardedManagedTable(table, table, "", message)
}

func (d mysqlMigrationDriver) dropGuardedManagedTable(table, guardTable, predicate, message string) error {
	name := quoteMigrationIdentifier(table)
	guardName := quoteMigrationIdentifier(guardTable)
	locks := guardName + " WRITE"
	if guardTable != table {
		locks += ", " + name + " WRITE"
	}
	return d.guardedDDL(locks, guardName+predicate, "DROP TABLE "+name, message)
}

func (d mysqlMigrationDriver) dropDefaultPostsPageSize() error {
	return d.guardedDDL("reading_settings WRITE", "reading_settings WHERE posts_per_page<>20",
		"ALTER TABLE reading_settings DROP COLUMN posts_per_page",
		"saved posts page size requires a verified pre-update backup")
}

func (d mysqlMigrationDriver) guardedDDL(locks, selection, ddl, message string) error {
	return d.runGuardedDDL(locks, "SELECT EXISTS (SELECT 1 FROM "+selection+")", ddl, message)
}

func (d mysqlMigrationDriver) runGuardedDDL(locks, check, ddl, message string) error {
	// InnoDB DDL commits independently. Keep the preflight and drop on one
	// connection so a writer cannot add rows after the check.
	conn, err := d.db.Conn(d.ctx)
	if err != nil {
		return err
	}
	defer conn.Close()
	if _, err = conn.ExecContext(d.ctx, "LOCK TABLES "+locks); err != nil {
		return err
	}
	defer conn.ExecContext(context.WithoutCancel(d.ctx), "UNLOCK TABLES")
	var used bool
	if err = conn.QueryRowContext(d.ctx, check).Scan(&used); err != nil {
		return err
	}
	if used {
		return errors.New(message)
	}
	_, err = conn.ExecContext(d.ctx, ddl)
	return err
}

func quoteMigrationIdentifier(name string) string {
	return "`" + strings.ReplaceAll(name, "`", "``") + "`"
}

func legacyPublicationTupleName(ctx context.Context, db *sql.DB) (string, error) {
	rows, err := db.QueryContext(ctx, `SELECT r.CONSTRAINT_NAME,r.UPDATE_RULE
		FROM information_schema.referential_constraints r JOIN information_schema.key_column_usage k
		ON k.CONSTRAINT_SCHEMA=r.CONSTRAINT_SCHEMA AND k.TABLE_NAME=r.TABLE_NAME AND k.CONSTRAINT_NAME=r.CONSTRAINT_NAME
		WHERE r.CONSTRAINT_SCHEMA=DATABASE() AND r.TABLE_NAME='published_field_values'
		AND r.REFERENCED_TABLE_NAME='published_items' AND k.REFERENCED_TABLE_SCHEMA=DATABASE()
		AND r.DELETE_RULE='CASCADE'
		GROUP BY r.CONSTRAINT_NAME,r.UPDATE_RULE
		HAVING GROUP_CONCAT(k.COLUMN_NAME ORDER BY k.ORDINAL_POSITION)='content_id,type_id,revision,publication_generation'
		AND GROUP_CONCAT(k.REFERENCED_COLUMN_NAME ORDER BY k.ORDINAL_POSITION)='content_id,type_id,revision,publication_generation'`)
	if err != nil {
		return "", err
	}
	defer rows.Close()
	var name string
	var hasCascade bool
	for rows.Next() {
		var constraint, updateRule string
		if err := rows.Scan(&constraint, &updateRule); err != nil {
			return "", err
		}
		switch updateRule {
		case "CASCADE":
			hasCascade = constraint == "published_field_values_tuple_fk" || hasCascade
		case "RESTRICT", "NO ACTION":
			if name != "" {
				return "", errors.New("multiple legacy publication tuple foreign keys")
			}
			name = constraint
		}
	}
	if err := rows.Err(); err != nil {
		return "", err
	}
	if name == "" {
		return "", errors.New("legacy publication tuple foreign key missing")
	}
	if !hasCascade {
		return "", errors.New("cascading publication tuple foreign key missing")
	}
	return name, nil
}
