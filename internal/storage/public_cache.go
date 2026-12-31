package storage

import (
	"context"
	"database/sql"
	"errors"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/builtinmodules"
	"github.com/RCooLeR/Pressprout/internal/content"
	"github.com/RCooLeR/Pressprout/internal/diagnostics"
)

// PublicRenderGate is the complete set of mutable pointers used by the current
// public renderer. It is comparable so the cache can test exact snapshots.
type PublicRenderGate struct {
	SiteProfile
	Item                                    PublishedItem
	TypeKey, TypeNamespace, TypeLabel       string
	LayoutKey                               string
	NavigationKey                           string
	NavigationGeneration                    int64
	TranslationGroupID                      uuid.UUID
	FeaturedImageVersionID                  uuid.UUID
	FeaturedImageWidth, FeaturedImageHeight int
	FeaturedImageMediaType                  string
	InlineImagesGeneration                  int64
	GalleryImagesGeneration                 int64
	ArticleLinksGeneration                  int64
	ModuleFieldsGeneration                  int64
	ModuleFieldPackages                     string // Sorted active release generations for this type.
	SchemaVersion                           int64
	FieldPolicyVersion                      int64 // Current schema policy can revoke fields on older revisions.
	NoIndex, Redirect, HasDiscussion        bool
	IsPostsPage                             bool
	RedirectStatus                          int
	AlternatesGeneration                    int64
	SettingsGeneration                      int64
	ThemeGeneration                         int64
	Theme                                   ThemeReference
	// Section is the article's page tree position and inherited site
	// section values, resolved in the same snapshot.
	Section SiteSectionPlacement
	// Modules are the built-in modules that are on; a change renders anew.
	Modules builtinmodules.Set
	// TermsGeneration is nonzero when the revision has categories or tags. It
	// changes when a term label or slug in the article's language does.
	TermsGeneration int64
	// FeaturedImageAlt and FeaturedImageCaption are the cover's media library
	// texts in the article's language, so editing them renders the page anew.
	FeaturedImageAlt, FeaturedImageCaption string
}

const publicGateSQL = `SELECT p.content_id,p.type_id,p.site_id,p.host_id,p.locale,p.title,p.canonical_path,
	p.revision,p.publication_generation,p.published_at,COALESCE(p.updated_at,p.published_at),t.api_key,t.namespace,t.label,r.kind,a.schema_version,t.active_schema_version,p.noindex,i.translation_group_id,
	COALESCE(theme.generation,0),COALESCE(theme.theme_id,''),COALESCE(theme.theme_version,''),COALESCE(theme.release_digest,''),COALESCE(a.layout_key,''),
	cover.version_id,COALESCE(cover.width,0),COALESCE(cover.height,0),COALESCE(cover.media_type,''),
	CASE WHEN r.kind='canonical' AND EXISTS (
		SELECT 1 FROM revision_inline_images im WHERE im.content_id=p.content_id AND im.revision=p.revision AND im.site_id=p.site_id
	) THEN COALESCE((
		SELECT g.generation FROM dependency_generations g WHERE g.site_id=p.site_id AND g.scope='inline-images' AND g.scope_key=''
	),0) ELSE 0 END,
	CASE WHEN r.kind='redirect' THEN r.redirect_status ELSE 0 END,
	CASE WHEN r.kind='canonical' AND a.has_public_article_links THEN COALESCE((
		SELECT SUM(g.generation) FROM dependency_generations g WHERE g.site_id=p.site_id AND g.scope='content'
			AND g.scope_key IN (p.locale, COALESCE((SELECT rs.default_locale FROM reading_settings rs WHERE rs.site_id=p.site_id AND rs.host_id=p.host_id), 'en'))
	),0) ELSE 0 END,
	(r.kind='canonical' AND ` + publicDiscussionEligible + `),
	CASE WHEN r.kind='canonical' AND EXISTS (
		SELECT 1 FROM revision_gallery_images g WHERE g.content_id=p.content_id AND g.revision=p.revision AND g.site_id=p.site_id
	) THEN COALESCE((
		SELECT d.generation FROM dependency_generations d WHERE d.site_id=p.site_id AND d.scope='inline-images' AND d.scope_key=''
	),0) ELSE 0 END,
	(r.kind='canonical' AND i.trashed=FALSE AND i.publication_generation=p.publication_generation AND ` + exactCorePageSQL + ` AND EXISTS (
		SELECT 1 FROM reading_posts_pages pp WHERE pp.site_id=p.site_id AND pp.host_id=p.host_id
			AND pp.locale=p.locale AND pp.content_id=p.content_id
	)),COALESCE(sp.site_title,''),COALESCE(sp.tagline,''),
	COALESCE(pt.ancestry,''),
	CASE WHEN r.kind='canonical' AND EXISTS (
		SELECT 1 FROM term_assignments ta WHERE ta.content_id=p.content_id AND ta.revision=p.revision
	) THEN 1+COALESCE((
		SELECT g.generation FROM dependency_generations g WHERE g.site_id=p.site_id AND g.scope='terms' AND g.scope_key=p.locale
	),0) ELSE 0 END,
	COALESCE(cover_text.alt,''),COALESCE(cover_text.caption,''),
 theme_garden.garden_id,COALESCE(theme_garden.main_slot,0),theme_garden.parent_garden_id
	FROM routes r
	JOIN published_items p ON p.content_id=r.content_id AND p.site_id=r.site_id
		AND (r.kind='redirect' OR p.host_id=r.host_id)
	JOIN routes c ON c.site_id=p.site_id AND c.host_id=p.host_id AND c.normalized_path=p.canonical_path
		AND c.content_id=p.content_id AND c.kind='canonical'
	JOIN content_types t ON t.type_id=p.type_id AND t.site_id=p.site_id AND t.provisioning_state='active'
	JOIN article_revisions a ON a.content_id=p.content_id AND a.type_id=p.type_id AND a.revision=p.revision
	JOIN content_items i ON i.site_id=p.site_id AND i.content_id=p.content_id
	LEFT JOIN reading_site_profiles sp ON r.kind='canonical' AND sp.site_id=p.site_id AND sp.host_id=p.host_id AND sp.locale=p.locale
	LEFT JOIN public_featured_media cover ON r.kind='canonical' AND cover.site_id=p.site_id AND cover.version_id=a.featured_image_version_id
	LEFT JOIN media_texts cover_text ON cover_text.site_id=cover.site_id AND cover_text.version_id=cover.version_id AND cover_text.locale=p.locale
	LEFT JOIN page_tree pt ON r.kind='canonical' AND pt.site_id=p.site_id AND pt.translation_group_id=i.translation_group_id
	LEFT JOIN gardens theme_garden ON theme_garden.site_id=p.site_id AND theme_garden.garden_id=p.host_id
	LEFT JOIN theme_activations theme ON theme.site_id=p.site_id AND theme.generation=(
		SELECT MAX(current_theme.generation) FROM theme_activations current_theme WHERE current_theme.site_id=p.site_id
	)
	WHERE r.site_id=? AND r.host_id=? AND r.normalized_path=? AND p.visibility='public'
		AND (r.kind='redirect' OR (r.kind='canonical' AND r.normalized_path=c.normalized_path))
		AND (p.host_id=r.host_id OR EXISTS (
			SELECT 1 FROM gardens g
			LEFT JOIN gardens gp ON gp.site_id=g.site_id AND gp.garden_id=g.parent_garden_id
			WHERE g.site_id=p.site_id AND g.garden_id=p.host_id
				AND g.state='open' AND (gp.garden_id IS NULL OR gp.state='open')
		))`

const renderDependenciesSQL = `SELECT scope,generation FROM dependency_generations
	WHERE site_id=? AND scope='alternates' AND scope_key=?
	UNION ALL SELECT scope,generation FROM dependency_generations
	WHERE site_id=? AND scope='settings' AND scope_key=''`

const renderBodyFrom = ` FROM article_revisions a
	LEFT JOIN site_seo_settings seo ON seo.site_id=? WHERE a.content_id=? AND a.revision=? AND a.type_id=?`

// PublicGate checks public eligibility and returns generation pointers in two
// indexed reads of one snapshot. It never loads the article body or renders.
func (s *Store) PublicGate(ctx context.Context, siteID, hostID uuid.UUID, escapedPath string) (PublicRenderGate, error) {
	gate, _, err := s.ReadArticleRender(ctx, siteID, hostID, escapedPath, false, nil)
	return gate, err
}

// ReadPublicRender loads the body, public fields and alternates in the same
// snapshot as the gate. A caller must use that gate as the only valid cache key.
func (s *Store) ReadPublicRender(ctx context.Context, siteID, hostID uuid.UUID, escapedPath string) (PublicRenderGate, PublicPage, error) {
	return s.ReadArticleRender(ctx, siteID, hostID, escapedPath, true, nil)
}

// NavigationSelector returns the menu declared by the pinned article template.
// It only needs the immutable theme, type, article ID and assigned layout.
type NavigationSelector func(context.Context, PublicRenderGate) (string, error)

// ReadArticleRender checks route ownership and the selected menu generation in
// one snapshot. Only a cold render needs the menu tree and its target routes.
func (s *Store) ReadArticleRender(ctx context.Context, siteID, hostID uuid.UUID, escapedPath string, load bool, menu NavigationSelector) (PublicRenderGate, PublicPage, error) {
	return s.readArticleRender(ctx, siteID, hostID, escapedPath, load, menu, false)
}

// ReadHTTPArticleRender lets public HTTP dispatch a selected posts page
// without loading its ordinary article body or rendering dependencies.
func (s *Store) ReadHTTPArticleRender(ctx context.Context, siteID, hostID uuid.UUID, escapedPath string, load bool, menu NavigationSelector) (PublicRenderGate, PublicPage, error) {
	return s.readArticleRender(ctx, siteID, hostID, escapedPath, load, menu, true)
}

func (s *Store) readArticleRender(ctx context.Context, siteID, hostID uuid.UUID, escapedPath string, load bool, menu NavigationSelector, postsMetadataOnly bool) (PublicRenderGate, PublicPage, error) {
	if siteID == uuid.Nil || hostID == uuid.Nil {
		return PublicRenderGate{}, PublicPage{}, ErrInvalid
	}
	path, err := normalizePath(escapedPath)
	if err != nil {
		return PublicRenderGate{}, PublicPage{}, err
	}
	// A cold module snapshot uses the pool. Resolve it before taking the
	// transaction's connection, including when the pool holds a single slot.
	modules := s.Modules(ctx)
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		return PublicRenderGate{}, PublicPage{}, err
	}
	defer tx.Rollback()
	gate, err := s.readPublicGate(ctx, tx, modules, siteID, hostID, path, menu, postsMetadataOnly)
	if err != nil {
		return PublicRenderGate{}, PublicPage{}, err
	}
	var page PublicPage
	if load {
		if postsMetadataOnly && gate.IsPostsPage {
			page = publicPageFromGate(gate)
		} else {
			page, err = s.loadPublicRender(ctx, tx, gate)
			if err != nil {
				return PublicRenderGate{}, PublicPage{}, err
			}
		}
	}
	return gate, page, tx.Commit()
}

func (s *Store) readPublicGate(ctx context.Context, tx *sql.Tx, modules builtinmodules.Set, siteID, hostID uuid.UUID, path string, menu NavigationSelector, postsMetadataOnly bool) (PublicRenderGate, error) {
	gate := PublicRenderGate{Modules: modules}
	var kind string
	var featuredImage uuid.NullUUID
	var themeGarden, themeParent uuid.NullUUID
	var mainSlot int
	p := &gate.Item
	started := time.Now()
	err := tx.QueryRowContext(ctx, s.bind(publicGateSQL), s.id(siteID), s.id(hostID), path).
		Scan(&p.ContentID, &p.TypeID, &p.SiteID, &p.HostID, &p.Locale, &p.Title, &p.Path, &p.Revision,
			&p.Generation, &p.PublishedAt, &p.UpdatedAt, &gate.TypeKey, &gate.TypeNamespace, &gate.TypeLabel, &kind, &gate.SchemaVersion, &gate.FieldPolicyVersion, &gate.NoIndex, &gate.TranslationGroupID,
			&gate.ThemeGeneration, &gate.Theme.ID, &gate.Theme.Version, &gate.Theme.Digest, &gate.LayoutKey, &featuredImage,
			&gate.FeaturedImageWidth, &gate.FeaturedImageHeight, &gate.FeaturedImageMediaType, &gate.InlineImagesGeneration, &gate.RedirectStatus, &gate.ArticleLinksGeneration, &gate.HasDiscussion, &gate.GalleryImagesGeneration, &gate.IsPostsPage,
			&gate.SiteTitle, &gate.Tagline, &gate.Section.Ancestry, &gate.TermsGeneration,
			&gate.FeaturedImageAlt, &gate.FeaturedImageCaption, &themeGarden, &mainSlot, &themeParent)
	diagnostics.SQL(ctx, "public_route_gate", publicGateSQL, started)
	if errors.Is(err, sql.ErrNoRows) {
		return PublicRenderGate{}, ErrNotFound
	}
	if err != nil {
		return PublicRenderGate{}, err
	}
	gate.Redirect = kind == "redirect"
	gate.HasDiscussion = gate.HasDiscussion && gate.Modules.On(builtinmodules.Discussion)
	gate.FeaturedImageVersionID = featuredImage.UUID
	// Normalize the SQL timestamp for key equality across pooled connections.
	p.PublishedAt = p.PublishedAt.UTC()
	p.UpdatedAt = p.UpdatedAt.UTC()
	if gate.Redirect || postsMetadataOnly && gate.IsPostsPage {
		return gate, nil
	}
	// Main and un-gardened hosts already have their complete theme in this
	// gate. Resolve only real child gardens, using the same pinned main state.
	// p.HostID is the publication's host, including remotely routed content.
	if themeGarden.Valid && mainSlot != 1 {
		main := ThemeState{Generation: gate.ThemeGeneration}
		if gate.Theme.ID != "" {
			theme := gate.Theme
			main.Active = &theme
		}
		effGen, effRef, _, err := s.effectiveGardenTheme(ctx, tx, p.SiteID, p.HostID, themeParent.UUID, main)
		if err != nil {
			return PublicRenderGate{}, err
		}
		gate.ThemeGeneration = effGen
		gate.Theme = ThemeReference{}
		if effRef != nil {
			gate.Theme = *effRef
		}
	}
	gate.Section.PageTree, gate.Section.GroupID = gate.Section.Ancestry != "", gate.TranslationGroupID
	if !gate.Section.PageTree {
		gate.Section.GroupID = uuid.Nil
	}
	if err := s.resolveGateSection(ctx, tx, &gate); err != nil {
		return PublicRenderGate{}, err
	}
	query := renderDependenciesSQL
	args := []any{s.id(siteID), gate.TranslationGroupID.String(), s.id(siteID)}
	if plan := s.projectionType(gate.TypeKey); plan != nil {
		query += ` UNION ALL SELECT scope,generation FROM dependency_generations
			WHERE site_id=? AND scope='module-projection' AND scope_key=? UNION ALL ` + plan.stateSQL
		args = append(args, s.id(siteID), p.ContentID.String())
		args = append(args, plan.args...)
	}
	var navSlots []uuid.UUID
	loadNavSlots := func() error {
		if len(navSlots) > 0 {
			return nil
		}
		var slotErr error
		navSlots, _, slotErr = s.gardenFallbackSlots(ctx, tx, siteID, p.HostID)
		return slotErr
	}
	if gate.Section.Reads() {
		// Tree navigation shows other pages' published titles and paths.
		query += ` UNION ALL SELECT scope,generation FROM dependency_generations WHERE site_id=? AND scope='tree' AND scope_key=''
			UNION ALL SELECT 'tree-content',generation FROM dependency_generations WHERE site_id=? AND scope='content' AND scope_key=?`
		args = append(args, s.id(siteID), s.id(siteID), p.Locale)
	}
	if gate.Section.Navigation == SiteSectionNavigationMenu {
		if err := loadNavSlots(); err != nil {
			return PublicRenderGate{}, err
		}
		placeholders := strings.Repeat("?,", len(navSlots)-1) + "?"
		query += ` UNION ALL SELECT 'section-navigation',generation FROM dependency_generations WHERE site_id=? AND scope='navigation' AND scope_key IN (` + placeholders + `)`
		args = append(args, s.id(siteID))
		for _, slot := range navSlots {
			args = append(args, gardenNavigationScopeKey(slot, p.Locale, gate.Section.MenuKey))
		}
	}
	if menu != nil {
		gate.NavigationKey, err = menu(ctx, gate)
		if err != nil {
			return PublicRenderGate{}, err
		}
		if gate.NavigationKey != "" {
			if !content.ValidNavigationKey(gate.NavigationKey) {
				return PublicRenderGate{}, ErrInvalid
			}
			if err := loadNavSlots(); err != nil {
				return PublicRenderGate{}, err
			}
			placeholders := strings.Repeat("?,", len(navSlots)-1) + "?"
			query += ` UNION ALL SELECT scope,generation FROM dependency_generations WHERE site_id=? AND scope='navigation' AND scope_key IN (` + placeholders + `)`
			args = append(args, s.id(siteID))
			for _, slot := range navSlots {
				args = append(args, gardenNavigationScopeKey(slot, p.Locale, gate.NavigationKey))
			}
		}
	}
	started = time.Now()
	rows, err := tx.QueryContext(ctx, s.bind(query), args...)
	defer diagnostics.SQL(ctx, "public_render_dependencies", query, started)
	if err != nil {
		return PublicRenderGate{}, err
	}
	defer rows.Close()
	var active []string
	for rows.Next() {
		var scope string
		var version int64
		if err := rows.Scan(&scope, &version); err != nil {
			return PublicRenderGate{}, err
		}
		switch scope {
		case "alternates":
			gate.AlternatesGeneration = version
		case "settings":
			gate.SettingsGeneration = version
		case "navigation":
			gate.NavigationGeneration += version
		case "module-projection":
			gate.ModuleFieldsGeneration = version
		case "tree":
			gate.Section.TreeGeneration = version
		case "tree-content":
			gate.Section.ContentGeneration = version
		case "section-navigation":
			gate.Section.MenuGeneration += version
		default:
			// Module IDs are qualified names, disjoint from the core scopes.
			active = append(active, scope+"="+strconv.FormatInt(version, 10))
		}
	}
	slices.Sort(active)
	gate.ModuleFieldPackages = strings.Join(active, ",")
	return gate, rows.Err()
}

func publicPageFromGate(gate PublicRenderGate) PublicPage {
	return PublicPage{
		PublishedArticle: PublishedArticle{PublishedItem: gate.Item, SchemaVersion: gate.SchemaVersion},
		TypeKey:          gate.TypeKey, TypeNamespace: gate.TypeNamespace, TypeLabel: gate.TypeLabel,
		LayoutKey: gate.LayoutKey, NoIndex: gate.NoIndex, Redirect: gate.Redirect, RedirectStatus: gate.RedirectStatus,
		HasDiscussion: gate.HasDiscussion, IsPostsPage: gate.IsPostsPage, SiteProfile: gate.SiteProfile, Section: gate.Section,
		Modules: gate.Modules,
	}
}

func (s *Store) loadPublicRender(ctx context.Context, tx *sql.Tx, gate PublicRenderGate) (PublicPage, error) {
	page := publicPageFromGate(gate)
	if gate.Redirect {
		return page, nil
	}
	if gate.FeaturedImageVersionID != uuid.Nil {
		page.FeaturedImageVersionID = &gate.FeaturedImageVersionID
		page.FeaturedImageWidth, page.FeaturedImageHeight = gate.FeaturedImageWidth, gate.FeaturedImageHeight
		page.FeaturedImageMediaType = gate.FeaturedImageMediaType
		page.FeaturedImageAlt, page.FeaturedImageCaption = gate.FeaturedImageAlt, gate.FeaturedImageCaption
	}
	p := gate.Item
	if gate.InlineImagesGeneration != 0 {
		var err error
		page.InlineImages, err = s.loadInlineRenditions(ctx, tx, p.SiteID, p.ContentID, p.Revision)
		if err != nil {
			return PublicPage{}, err
		}
	}
	started := time.Now()
	var body, defaults []byte
	var overrides sql.NullString
	query := "SELECT a.body,seo.definition"
	columns := []any{&body, &defaults}
	if gate.ModuleFieldPackages != "" {
		query += ",a.module_overrides"
		columns = append(columns, &overrides)
	}
	query += renderBodyFrom
	err := tx.QueryRowContext(ctx, s.bind(query), s.id(p.SiteID), s.id(p.ContentID), p.Revision, s.id(p.TypeID)).Scan(columns...)
	diagnostics.SQL(ctx, "public_revision_body", query, started)
	if err != nil {
		return PublicPage{}, err
	}
	page.Body, err = s.expandSections(ctx, tx, sectionRead{site: p.SiteID, locale: p.Locale, approveOnly: true, includeRetired: true}, p.ContentID, body)
	if err != nil {
		return PublicPage{}, err
	}
	if gate.ModuleFieldPackages != "" {
		active := map[string]bool{}
		for key := range strings.SplitSeq(gate.ModuleFieldPackages, ",") {
			id, _, _ := strings.Cut(key, "=")
			active[id] = true
		}
		page.ModuleFields, err = s.moduleFieldValues(ctx, tx, p, s.projectionType(gate.TypeKey), active, overrides)
		if err != nil {
			return PublicPage{}, err
		}
	}
	page.SEOSettings, err = decodeSiteSEO(defaults)
	if err != nil {
		return PublicPage{}, err
	}
	page.Fields, err = s.loadThemeFields(ctx, tx, gate)
	if err != nil {
		return PublicPage{}, err
	}
	if gate.TermsGeneration != 0 {
		page.Categories, page.Tags, err = s.articleTerms(ctx, tx, p.SiteID, p.ContentID, p.Revision, p.Locale)
		if err != nil {
			return PublicPage{}, err
		}
	}
	if !page.NoIndex {
		page.Alternates, err = s.languageAlternates(ctx, tx, p.SiteID, p.HostID, gate.TranslationGroupID)
		if err != nil {
			return PublicPage{}, err
		}
	}
	if gate.NavigationGeneration != 0 {
		page.Navigation, err = s.navigationLinks(ctx, tx, p.SiteID, p.HostID, p.Locale, gate.NavigationKey)
		if err != nil {
			return PublicPage{}, err
		}
	}

	if page.PageTree, page.SiteSection, err = s.loadPublicPageTree(ctx, tx, gate); err != nil {
		return PublicPage{}, err
	}
	if err := s.preparePublicAggregates(ctx, tx, gate, &page); err != nil {
		return PublicPage{}, err
	}
	return page, nil
}
