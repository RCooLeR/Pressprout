package storage

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"github.com/RCooLeR/Pressprout/internal/builtinmodules"
	"github.com/RCooLeR/Pressprout/internal/content"
	"github.com/google/uuid"
)

// PreviewTarget is an exact revision scoped to an authenticated editorial session.
type PreviewTarget struct {
	GardenID      uuid.UUID
	TypeID        uuid.UUID
	OwnerID       uuid.UUID
	Locale        string
	User          SiteUser
	SessionExpiry time.Time
}

// PreviewGrant stores the digest of a bearer scoped to one revision and theme.
type PreviewGrant struct {
	ID, SiteID, HostID, ContentID uuid.UUID
	SessionDigest                 [32]byte
	TokenDigest                   [32]byte
	Revision                      int64
	ThemeGeneration               int64
	Theme                         *ThemeReference
	ExpiresAt                     time.Time
	FlexibleRowID                 *uuid.UUID
}

// PreviewPage contains only the scoped revision's prepared presentation inputs.
type PreviewPage struct {
	SiteProfile
	ContentID                               uuid.UUID
	GardenID                                uuid.UUID
	OwnerID                                 uuid.UUID
	User                                    SiteUser
	Locale                                  string
	Title                                   string
	TypeKey, TypeLabel, TypeNamespace, Path string
	TypeID                                  uuid.UUID
	LayoutKey                               string
	Body                                    json.RawMessage
	Revision                                int64
	ThemeGeneration                         int64
	Theme                                   *ThemeReference
	SEOSettings                             content.SiteSEO
	Fields                                  content.ThemeFields
	FlexibleRow                             *content.FlexibleRow
	ModuleFields                            map[string]int64
	FeaturedImage                           *PreviewFeaturedImage
	InlineImages                            map[uuid.UUID]FeaturedRendition
	// PublishedAt is the edition's publication time, zero before the first.
	PublishedAt time.Time
	// UnpublishedLinks lists draft or unpublished articles whose links were
	// omitted from visible article-reference fields during preview rendering.
	UnpublishedLinks []PreviewUnpublishedLink
}

// PreviewUnpublishedLink identifies one article link omitted from a preview
// because the target is not publicly published in the required locale.
type PreviewUnpublishedLink struct {
	ContentID uuid.UUID
	Locale    string
	Title     string
}

// PreviewFeaturedImage contains the approved rendition for a pinned preview revision.
type PreviewFeaturedImage struct {
	VersionID uuid.UUID
	Rendition FeaturedRendition
}

// PreviewFeaturedAsset carries the approved rendition and its current scope.
type PreviewFeaturedAsset struct {
	ContentID uuid.UUID
	GardenID  uuid.UUID
	TypeID    uuid.UUID
	OwnerID   uuid.UUID
	Locale    string
	User      SiteUser
	Rendition FeaturedRendition
}

// Previews come with content, SEO or publishing, like reading drafts,
// evaluated across the user's active multi-grants on the article's garden,
// language and content type.
func previewArticleGrantGate(now time.Time) (string, []any) {
	pred, args := userHasArticleGrantSQL("u", "i.garden_id", "i.locale", "i.type_id", "i.owner_id", 0, true, now)
	return " AND " + pred, args
}

// A preview is held by a desk session s or an agent connection c. Either way
// it acts as the site user u, under the same multi-grant and draft rules.
const previewTargetJoins = `
	JOIN content_items i ON i.site_id=u.site_id
	JOIN content_types t ON t.site_id=i.site_id AND t.type_id=i.type_id
		AND t.provisioning_state='active'
	JOIN article_revisions a ON a.content_id=i.content_id AND a.type_id=i.type_id`

const previewTargetItemBase = ` AND i.content_id=? AND a.revision=? AND i.trashed=FALSE`

const previewTargetFrom = `FROM user_sessions s
	JOIN site_users u ON u.site_id=s.site_id AND u.user_id=s.user_id
		AND u.credential_version=s.credential_version` + previewTargetJoins

const previewTargetScopeBase = ` WHERE s.site_id=? AND s.token_digest=? AND s.expires_at>?` + previewTargetItemBase

// The agent form sees the target through a connection that is neither revoked
// nor expired and holds a scope that reads drafts.
const previewAgentTargetFrom = `FROM agent_connections c
	JOIN site_users u ON u.site_id=c.site_id AND u.user_id=c.actor_id
		AND u.credential_version=c.credential_version` + previewTargetJoins

const previewAgentTargetScopeBase = ` WHERE c.site_id=? AND c.connection_id=? AND c.revoked_at IS NULL AND c.expires_at>?
		AND ` + agentReadsDraftsSQL + previewTargetItemBase

// previewHolder joins a grant's holder and the user it acts as.
const previewHolder = `
	LEFT JOIN user_sessions s ON s.site_id=p.site_id AND s.token_digest=p.session_digest
	LEFT JOIN agent_connections c ON c.site_id=p.site_id AND c.connection_id=p.agent_connection_id
	JOIN site_users u ON u.site_id=p.site_id AND u.user_id=COALESCE(s.user_id,c.actor_id)
		AND u.credential_version=COALESCE(s.credential_version,c.credential_version)`

// previewHolderLive keeps a session that has not expired, or a connection that
// has not expired, is not revoked and still reads drafts. It takes the time.
const previewHolderLive = ` AND COALESCE(s.expires_at,c.expires_at)>?
	AND (s.token_digest IS NOT NULL OR (c.revoked_at IS NULL AND ` + agentReadsDraftsSQL + `))`

const previewGrantFrom = `FROM preview_grants p` + previewHolder + `
	JOIN content_items i ON i.site_id=p.site_id AND i.content_id=p.content_id AND i.locale=p.locale
	JOIN content_types t ON t.site_id=i.site_id AND t.type_id=i.type_id AND t.provisioning_state='active'
	JOIN article_revisions a ON a.content_id=i.content_id AND a.type_id=i.type_id AND a.revision=p.revision`

const previewFeaturedJoin = ` LEFT JOIN public_featured_media f ON f.site_id=i.site_id AND f.version_id=a.featured_image_version_id`

const previewGrantScopeBase = `WHERE p.site_id=? AND p.token_digest=? AND p.expires_at>?` + previewHolderLive + `
	AND i.trashed=FALSE`

func (s *Store) PreviewTarget(ctx context.Context, siteID uuid.UUID, session [32]byte, contentID uuid.UUID, revision int64, now time.Time) (PreviewTarget, error) {
	result := PreviewTarget{User: SiteUser{SiteID: siteID}}
	gate, gateArgs := previewArticleGrantGate(now)
	args := append([]any{s.id(siteID), session[:], now.UTC(), s.id(contentID), revision}, gateArgs...)
	err := s.db.QueryRowContext(ctx, s.bind(`SELECT i.garden_id,i.type_id,i.owner_id,i.locale,u.user_id,u.username,s.expires_at `+
		previewTargetFrom+previewTargetScopeBase+gate), args...).
		Scan(&result.GardenID, &result.TypeID, &result.OwnerID, &result.Locale, &result.User.UserID, &result.User.Username, &result.SessionExpiry)
	if errors.Is(err, sql.ErrNoRows) {
		return PreviewTarget{}, ErrNotFound
	}
	if err != nil {
		return PreviewTarget{}, err
	}
	grants, nextExp, err := s.loadUserGrants(ctx, s.db, siteID, result.User.UserID, true, now.UTC())
	if err != nil {
		return PreviewTarget{}, err
	}
	result.User.UserGrant = buildUserGrant(result.User.UserID, grants, nextExp)
	result.SessionExpiry = minExpiry(result.SessionExpiry, nextExp)
	return result, nil
}

// AgentPreviewLimit bounds the unexpired preview links of one agent connection.
const AgentPreviewLimit = 20

// previewHolding describes who holds a new grant: its holder columns
// (session_digest, agent_connection_id) as selected from the target, the
// target query, the scope arguments before the item's, and the grant column
// and value naming the holder.
type previewHolding struct {
	columns, from, scope string
	scopeArgs            []any
	column               string
	value                any
	limit                int
}

func checkPreviewGrant(grant PreviewGrant, now time.Time) (ThemeReference, error) {
	if grant.ID == uuid.Nil || grant.SiteID == uuid.Nil || grant.ContentID == uuid.Nil ||
		grant.Revision < 1 || grant.ThemeGeneration < 0 || !grant.ExpiresAt.After(now) ||
		(grant.FlexibleRowID != nil && *grant.FlexibleRowID == uuid.Nil) {
		return ThemeReference{}, ErrInvalid
	}
	var theme ThemeReference
	if grant.Theme != nil {
		theme = *grant.Theme
		if theme.ID == "" || theme.Version == "" || len(theme.Digest) != 64 {
			return ThemeReference{}, ErrInvalid
		}
	}
	return theme, nil
}

// CreatePreview inserts a grant only while the session and its scope remain valid.
func (s *Store) CreatePreview(ctx context.Context, grant PreviewGrant, now time.Time) error {
	theme, err := checkPreviewGrant(grant, now)
	if err != nil {
		return err
	}
	holding := previewHolding{columns: "s.token_digest,NULL", from: previewTargetFrom, scope: previewTargetScopeBase,
		scopeArgs: []any{s.id(grant.SiteID), grant.SessionDigest[:], now.UTC()}, column: "session_digest", value: grant.SessionDigest[:]}
	return s.runWrite(ctx, func(tx *sql.Tx) error {
		return s.insertPreview(ctx, tx, grant, theme, holding, now)
	})
}

// CreateAgentPreview issues a grant held by an agent connection, as
// CreatePreview does for a desk session: the connection must be live and hold
// a scope that reads drafts, and its user must be able to preview the
// revision. The grant ends no later than the connection; revoking it, or
// signing its user out everywhere, ends the grant too. It returns the expiry.
func (s *Store) CreateAgentPreview(ctx context.Context, a RemoteMCPAuthority, grant PreviewGrant, now time.Time) (time.Time, error) {
	now = now.UTC()
	theme, err := checkPreviewGrant(grant, now)
	if err != nil {
		return time.Time{}, err
	}
	if grant.SiteID != a.SiteID {
		return time.Time{}, ErrInvalid
	}
	err = s.runWrite(ctx, func(tx *sql.Tx) error {
		acc, _, connection, err := s.lockAgentConnection(ctx, tx, a)
		if err != nil {
			return err
		}
		if !acc.Anywhere(CapReadDraft) {
			return ErrForbidden
		}
		var gardenID, typeID, ownerID uuid.UUID
		var locale string
		var trashed bool
		err = tx.QueryRowContext(ctx, s.bind(`SELECT garden_id,locale,type_id,owner_id,trashed FROM content_items
			WHERE site_id=? AND content_id=?`), s.id(a.SiteID), s.id(grant.ContentID)).
			Scan(&gardenID, &locale, &typeID, &ownerID, &trashed)
		if errors.Is(err, sql.ErrNoRows) || (err == nil && trashed) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		if !acc.Item(CapPreview, TargetFor(gardenID, locale, typeID, ownerID)) {
			return ErrForbidden
		}
		var expires, approved time.Time
		if err := tx.QueryRowContext(ctx, s.bind("SELECT expires_at,approved_at FROM agent_connections WHERE site_id=? AND connection_id=?"),
			s.id(a.SiteID), s.id(connection.id)).Scan(&expires, &approved); err != nil {
			return err
		}
		settings, err := s.agentSettings(ctx, tx, a.SiteID)
		if err != nil {
			return err
		}
		ends := minRemoteDeadline(expires.UTC(), approved.UTC().Add(settings.ConnectionLifetime()))
		grant.ExpiresAt = minRemoteDeadline(grant.ExpiresAt.UTC(), ends).Truncate(time.Microsecond)
		if !grant.ExpiresAt.After(now) {
			return ErrForbidden
		}
		holding := previewHolding{columns: "NULL,c.connection_id", from: previewAgentTargetFrom, scope: previewAgentTargetScopeBase,
			scopeArgs: []any{s.id(a.SiteID), s.id(connection.id), now}, column: "agent_connection_id", value: s.id(connection.id), limit: s.Limits().AgentMaxPreviewLinks}
		return s.insertPreview(ctx, tx, grant, theme, holding, now)
	})
	if err != nil {
		return time.Time{}, err
	}
	return grant.ExpiresAt, nil
}

func (s *Store) insertPreview(ctx context.Context, tx *sql.Tx, grant PreviewGrant, theme ThemeReference, holding previewHolding, now time.Time) error {
	// Take the same item lock as trash before touching any grants. A
	// grant issued before trash is deleted by it; one arriving later
	// cannot be inserted for the trashed item.
	var present int
	err := tx.QueryRowContext(ctx, s.bind(`SELECT 1 FROM content_items
		WHERE site_id=? AND content_id=? AND trashed=FALSE FOR UPDATE`),
		s.id(grant.SiteID), s.id(grant.ContentID)).Scan(&present)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, s.bind(`DELETE FROM preview_grants
		WHERE site_id=? AND `+holding.column+`=? AND expires_at<=?`),
		s.id(grant.SiteID), holding.value, now.UTC()); err != nil {
		return err
	}
	if holding.limit > 0 {
		var live int
		if err := tx.QueryRowContext(ctx, s.bind(`SELECT COUNT(*) FROM preview_grants WHERE site_id=? AND `+holding.column+`=?`),
			s.id(grant.SiteID), holding.value).Scan(&live); err != nil {
			return err
		}
		if live >= holding.limit {
			return ErrConflict
		}
	}
	gate, gateArgs := previewArticleGrantGate(now)
	item := append([]any{s.id(grant.ContentID), grant.Revision}, gateArgs...)
	// Recheck the live holder and target in the insert after template validation.
	args := append([]any{grant.TokenDigest[:], s.id(grant.ID), grant.ThemeGeneration, theme.ID, theme.Version, theme.Digest,
		grant.ExpiresAt.UTC(), s.nullID(grant.FlexibleRowID)}, holding.scopeArgs...)
	res, err := tx.ExecContext(ctx, s.bind(`INSERT INTO preview_grants
		(site_id,session_digest,agent_connection_id,token_digest,preview_id,content_id,revision,locale,
		theme_generation,theme_id,theme_version,theme_digest,expires_at,flexible_row_id,site_title,tagline)
		SELECT u.site_id,`+holding.columns+`,?,?,i.content_id,a.revision,i.locale,?,?,?,?,?,?,
		COALESCE(sp.site_title,''),COALESCE(sp.tagline,'') `+holding.from+`
		LEFT JOIN reading_site_profiles sp ON sp.site_id=i.site_id AND sp.host_id=i.garden_id AND sp.locale=i.locale`+holding.scope+gate),
		append(args, item...)...)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err == nil && n != 1 {
		return ErrNotFound
	}
	if err != nil || grant.FlexibleRowID == nil {
		return err
	}
	// The authorized insert is still uncommitted. Reject a missing or
	// undisclosed occurrence before issuing any usable credential.
	published := PublishedItem{SiteID: grant.SiteID, ContentID: grant.ContentID, Revision: grant.Revision}
	var retained, active int64
	if err := tx.QueryRowContext(ctx, s.bind(`SELECT i.type_id,i.locale,a.schema_version,t.active_schema_version `+holding.from+holding.scope+gate),
		append(append([]any{}, holding.scopeArgs...), item...)...).
		Scan(&published.TypeID, &published.Locale, &retained, &active); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		return err
	}
	return s.validateFlexiblePreviewRow(ctx, tx, published, retained, active, *grant.FlexibleRowID)
}

// loadPreviewHolderAccess resolves the live user grant and effective Access for
// a preview grant holder (either a desk session or an OAuth agent connection).
// For an agent-held preview, it rechecks the Agents module, shortened lifetime,
// client allowlist, restore epoch, per-grant CapAgents eligibility, and OAuth
// scope narrowing, and verifies CapPreview on target.
func (s *Store) loadPreviewHolderAccess(ctx context.Context, tx *sql.Tx, siteID, userID uuid.UUID, agentConnID uuid.NullUUID, target Target, now time.Time) (UserGrant, Access, error) {
	grants, nextExp, err := s.loadUserGrants(ctx, tx, siteID, userID, true, now.UTC())
	if err != nil {
		return UserGrant{}, Access{}, err
	}
	ug := buildUserGrant(userID, grants, nextExp)
	if !agentConnID.Valid {
		acc := ug.Access()
		if !acc.Item(CapPreview, target) {
			return UserGrant{}, Access{}, ErrNotFound
		}
		return ug, acc, nil
	}
	var scopes RoleCapabilities
	var approved, expires time.Time
	var revoked sql.NullTime
	var epoch uuid.NullUUID
	var clientID string
	err = tx.QueryRowContext(ctx, s.bind(`SELECT capabilities,approved_at,expires_at,revoked_at,restore_epoch,client_id
		FROM agent_connections WHERE site_id=? AND connection_id=? AND actor_id=?`),
		s.id(siteID), s.id(agentConnID.UUID), s.id(userID)).
		Scan(&scopes, &approved, &expires, &revoked, &epoch, &clientID)
	if errors.Is(err, sql.ErrNoRows) {
		return UserGrant{}, Access{}, ErrNotFound
	}
	if err != nil {
		return UserGrant{}, Access{}, err
	}
	agentsOn, err := s.moduleOnTx(ctx, tx, builtinmodules.Agents)
	if err != nil {
		return UserGrant{}, Access{}, err
	}
	settings, err := s.agentSettings(ctx, tx, siteID)
	if err != nil {
		return UserGrant{}, Access{}, err
	}
	var currentEpoch uuid.UUID
	var restorePhase string
	if recErr := tx.QueryRowContext(ctx, "SELECT cache_epoch,phase FROM "+s.restoreTable()+" WHERE singleton=1").Scan(&currentEpoch, &restorePhase); recErr != nil && !errors.Is(recErr, sql.ErrNoRows) {
		return UserGrant{}, Access{}, recErr
	} else if recErr == nil && restorePhase != "ready" {
		return UserGrant{}, Access{}, ErrNotFound
	}
	nowUTC := now.UTC()
	if revoked.Valid || !nowUTC.Before(expires.UTC()) || !nowUTC.Before(approved.UTC().Add(settings.ConnectionLifetime())) ||
		!agentsOn || !settings.allowsClient(clientID) || epoch.UUID != currentEpoch {
		return UserGrant{}, Access{}, ErrNotFound
	}
	ag := agentGrantsOf(ug)
	if ag.Held()&capAgents == 0 {
		return UserGrant{}, Access{}, ErrNotFound
	}
	acc := ag.Access().narrowCapabilities(scopes)
	if !acc.Item(CapPreview, target) {
		return UserGrant{}, Access{}, ErrNotFound
	}
	return ag, acc, nil
}

// PreviewPage gates the pinned revision on current user, session and grant state.
func (s *Store) PreviewPage(ctx context.Context, siteID, hostID uuid.UUID, digest [32]byte, now time.Time) (PreviewPage, error) {
	// Permission, pinned revision and disclosure policy must describe the
	// same snapshot while a session, schema or grant is changing.
	// Resolving current grants takes shared row locks, so PostgreSQL requires
	// a writable transaction even though this operation changes no data.
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead})
	if err != nil {
		return PreviewPage{}, err
	}
	defer tx.Rollback()
	result := PreviewPage{User: SiteUser{SiteID: siteID}}
	var gardenID, typeID, ownerID uuid.UUID
	var agentConnID uuid.NullUUID
	var schemaVersion, policyVersion int64
	var theme ThemeReference
	var body sql.NullString
	var rowID uuid.NullUUID
	var defaults []byte
	var featuredVersion uuid.NullUUID
	var checksum sql.NullString
	var size, width, height sql.NullInt64
	var mediaType sql.NullString
	var hasInline bool
	var publishedAt sql.NullTime
	var overrides sql.NullString
	gate, gateArgs := previewArticleGrantGate(now)
	qArgs := append([]any{s.id(siteID), digest[:], now.UTC(), now.UTC()}, gateArgs...)
	err = tx.QueryRowContext(ctx, s.bind(`SELECT i.content_id,i.garden_id,i.owner_id,i.locale,a.title,t.api_key,t.label,t.namespace,COALESCE(pi.canonical_path,''),COALESCE(a.layout_key,''),
		CASE WHEN p.flexible_row_id IS NULL THEN a.body END,a.revision,p.flexible_row_id,
		i.type_id,a.schema_version,t.active_schema_version,a.module_overrides,
		p.site_title,p.tagline,
		p.theme_generation,p.theme_id,p.theme_version,p.theme_digest,u.user_id,u.username,p.agent_connection_id,seo.definition,
		f.version_id,f.checksum,f.byte_length,f.width,f.height,f.media_type,
		pi.published_at,
		EXISTS (SELECT 1 FROM revision_inline_images im WHERE im.content_id=p.content_id AND im.revision=p.revision AND im.site_id=p.site_id) `+previewGrantFrom+previewFeaturedJoin+`
		LEFT JOIN published_items pi ON pi.content_id=i.content_id AND pi.site_id=i.site_id
LEFT JOIN site_seo_settings seo ON seo.site_id=i.site_id `+previewGrantScopeBase+gate), qArgs...).
		Scan(&result.ContentID, &gardenID, &ownerID, &result.Locale, &result.Title, &result.TypeKey, &result.TypeLabel, &result.TypeNamespace, &result.Path, &result.LayoutKey, &body, &result.Revision, &rowID,
			&typeID, &schemaVersion, &policyVersion, &overrides,
			&result.SiteTitle, &result.Tagline,
			&result.ThemeGeneration, &theme.ID, &theme.Version, &theme.Digest,
			&result.User.UserID, &result.User.Username, &agentConnID, &defaults,
			&featuredVersion, &checksum, &size, &width, &height, &mediaType, &publishedAt, &hasInline)
	if errors.Is(err, sql.ErrNoRows) {
		return PreviewPage{}, ErrNotFound
	}
	if err != nil {
		return PreviewPage{}, err
	}
	target := TargetFor(gardenID, result.Locale, typeID, ownerID)
	ug, acc, err := s.loadPreviewHolderAccess(ctx, tx, siteID, result.User.UserID, agentConnID, target, now)
	if err != nil {
		return PreviewPage{}, err
	}
	result.User.UserGrant = ug
	if err := result.SiteProfile.validate(); err != nil {
		return PreviewPage{}, err
	}
	result.GardenID = gardenID
	result.TypeID = typeID
	result.OwnerID = ownerID
	if theme.ID != "" {
		result.Theme = &theme
	}
	if publishedAt.Valid {
		result.PublishedAt = publishedAt.Time.UTC()
	}
	effectiveHost := gardenID
	if effectiveHost == uuid.Nil {
		effectiveHost = hostID
	}
	item := PublishedItem{SiteID: siteID, HostID: effectiveHost, Locale: result.Locale, ContentID: result.ContentID, TypeID: typeID, Revision: result.Revision}
	if rowID.Valid {
		// Row grants cannot render the article, its blocks, navigation or
		// module data. Reapply the active disclosure policy on every read.
		result.FlexibleRow, err = s.loadFlexiblePreviewRow(ctx, tx, item, schemaVersion, policyVersion, rowID.UUID)
		if err != nil {
			return PreviewPage{}, err
		}
		result.Title, result.TypeKey, result.LayoutKey = "", "", ""
		return result, tx.Commit()
	}
	if featuredVersion.Valid {
		result.FeaturedImage = &PreviewFeaturedImage{
			VersionID: featuredVersion.UUID,
			Rendition: FeaturedRendition{
				Checksum: checksum.String, Size: size.Int64, Width: int(width.Int64), Height: int(height.Int64),
				MediaType: mediaType.String,
			},
		}
	}
	if hasInline {
		result.InlineImages, err = s.loadInlineRenditions(ctx, tx, siteID, result.ContentID, result.Revision)
		if err != nil {
			return PreviewPage{}, err
		}
	}
	result.SEOSettings, err = decodeSiteSEO(defaults)
	if err != nil {
		return PreviewPage{}, err
	}
	result.Body, err = s.expandSections(ctx, tx, sectionRead{site: siteID, gardenID: effectiveHost, locale: result.Locale, includeRetired: true, allow: func(section uuid.UUID) bool {
		return acc.Item(CapReadDraft, target)
	}}, result.ContentID, json.RawMessage(body.String))
	if err != nil {
		return PreviewPage{}, err
	}
	if plan := s.projectionType(result.TypeKey); plan != nil {
		active, err := s.eligibleFieldOwners(ctx, tx, plan)
		if err != nil {
			return PreviewPage{}, err
		}
		result.ModuleFields, err = s.moduleFieldValues(ctx, tx, item, plan, active, overrides)
		if err != nil {
			return PreviewPage{}, err
		}
	}
	result.Fields, result.UnpublishedLinks, err = s.loadPreviewThemeFields(ctx, tx, item, schemaVersion, policyVersion, acc)
	if err != nil {
		return PreviewPage{}, err
	}
	return result, tx.Commit()
}

// PreviewFeaturedRendition resolves only the image pinned by this grant.
func (s *Store) PreviewFeaturedRendition(ctx context.Context, siteID uuid.UUID, digest [32]byte, version uuid.UUID, now time.Time) (PreviewFeaturedAsset, error) {
	result := PreviewFeaturedAsset{User: SiteUser{SiteID: siteID}}
	// Like PreviewPage, resolving current grants takes shared row locks.
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead})
	if err != nil {
		return PreviewFeaturedAsset{}, err
	}
	defer tx.Rollback()
	var agentConnID uuid.NullUUID
	gate, gateArgs := previewArticleGrantGate(now)
	qArgs := append([]any{s.id(siteID), digest[:], now.UTC(), now.UTC()}, gateArgs...)
	qArgs = append(qArgs, s.id(version))
	err = tx.QueryRowContext(ctx, s.bind(`SELECT i.content_id,i.garden_id,i.type_id,i.owner_id,i.locale,u.user_id,p.agent_connection_id,
		f.checksum,f.byte_length,f.width,f.height,f.media_type `+previewGrantFrom+previewFeaturedJoin+" "+previewGrantScopeBase+gate+` AND p.flexible_row_id IS NULL AND f.version_id=?`),
		qArgs...).
		Scan(&result.ContentID, &result.GardenID, &result.TypeID, &result.OwnerID, &result.Locale, &result.User.UserID, &agentConnID,
			&result.Rendition.Checksum, &result.Rendition.Size, &result.Rendition.Width, &result.Rendition.Height, &result.Rendition.MediaType)
	if errors.Is(err, sql.ErrNoRows) {
		return PreviewFeaturedAsset{}, ErrNotFound
	}
	if err != nil {
		return PreviewFeaturedAsset{}, err
	}
	target := TargetFor(result.GardenID, result.Locale, result.TypeID, result.OwnerID)
	ug, _, err := s.loadPreviewHolderAccess(ctx, tx, siteID, result.User.UserID, agentConnID, target, now)
	if err != nil {
		return PreviewFeaturedAsset{}, err
	}
	result.User.UserGrant = ug
	return result, tx.Commit()
}

// PreviewSummary identifies an issued preview without exposing its bearer URL.
type PreviewSummary struct {
	ID            uuid.UUID  `json:"id"`
	Revision      int64      `json:"revision"`
	FlexibleRowID *uuid.UUID `json:"flexible_row_id,omitempty"`
	ThemeID       string     `json:"theme_id,omitempty"`
	ThemeVersion  string     `json:"theme_version,omitempty"`
	ExpiresAt     time.Time  `json:"expires_at"`
}

func (s *Store) ListPreviews(ctx context.Context, siteID uuid.UUID, session [32]byte, contentID uuid.UUID, now time.Time) ([]PreviewSummary, error) {
	rows, err := s.db.QueryContext(ctx, s.bind(`SELECT preview_id,revision,flexible_row_id,theme_id,theme_version,expires_at
 FROM preview_grants WHERE site_id=? AND session_digest=? AND content_id=? AND expires_at>?
 ORDER BY expires_at,preview_id`), s.id(siteID), session[:], s.id(contentID), now.UTC())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := []PreviewSummary{}
	for rows.Next() {
		var item PreviewSummary
		var row uuid.NullUUID
		if err := rows.Scan(&item.ID, &item.Revision, &row, &item.ThemeID, &item.ThemeVersion, &item.ExpiresAt); err != nil {
			return nil, err
		}
		if row.Valid {
			item.FlexibleRowID = &row.UUID
		}
		items = append(items, item)
	}
	return items, rows.Err()
}

// RevokePreview deletes one grant owned by this session and content item.
func (s *Store) RevokePreview(ctx context.Context, siteID uuid.UUID, session [32]byte, contentID, id uuid.UUID) error {
	return s.runWrite(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, s.bind(`DELETE FROM preview_grants
			WHERE site_id=? AND session_digest=? AND content_id=? AND preview_id=?`),
			s.id(siteID), session[:], s.id(contentID), s.id(id))
		return err
	})
}
