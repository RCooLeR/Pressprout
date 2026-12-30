package storage

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"slices"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/content"
)

// ReadPasswordArticle loads the current protected edition using the same
// field, section and navigation visibility rules as the public renderer.
func (s *Store) ReadPasswordArticle(ctx context.Context, authorized ArticlePasswordGate, menu NavigationSelector) (PublicRenderGate, PublicPage, error) {
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		return PublicRenderGate{}, PublicPage{}, err
	}
	defer tx.Rollback()
	if err := s.checkPasswordArticleGate(ctx, tx, authorized); err != nil {
		return PublicRenderGate{}, PublicPage{}, err
	}
	const query = `SELECT p.type_id,p.title,p.published_at,COALESCE(p.updated_at,p.published_at),
		t.api_key,t.namespace,t.label,a.schema_version,t.active_schema_version,COALESCE(a.layout_key,''),
		cover.version_id,COALESCE(cover.width,0),COALESCE(cover.height,0),COALESCE(cover.media_type,''),COALESCE(cover_text.alt,''),COALESCE(cover_text.caption,''),
		COALESCE(theme.theme_id,''),COALESCE(theme.theme_version,''),COALESCE(theme.release_digest,''),
		COALESCE(sp.site_title,''),COALESCE(sp.tagline,'')
		FROM published_items p` + canonicalPublicationJoins + `
		LEFT JOIN reading_site_profiles sp ON sp.site_id=p.site_id AND sp.host_id=p.host_id AND sp.locale=p.locale
		LEFT JOIN public_featured_media cover ON cover.site_id=p.site_id AND cover.version_id=a.featured_image_version_id
		LEFT JOIN media_texts cover_text ON cover_text.site_id=cover.site_id AND cover_text.version_id=cover.version_id AND cover_text.locale=p.locale
		LEFT JOIN theme_activations theme ON theme.site_id=p.site_id AND theme.generation=(
			SELECT MAX(current_theme.generation) FROM theme_activations current_theme WHERE current_theme.site_id=p.site_id
		)
		WHERE p.site_id=? AND p.content_id=?`
	gate := PublicRenderGate{NoIndex: true, Modules: s.Modules(ctx), Item: PublishedItem{
		SiteID: authorized.SiteID, HostID: authorized.HostID, ContentID: authorized.ContentID,
		Path: authorized.Path, Locale: authorized.Locale, Revision: authorized.Revision, Generation: authorized.Generation,
	}}
	p := &gate.Item
	var cover uuid.NullUUID
	err = tx.QueryRowContext(ctx, s.bind(query), s.id(p.SiteID), s.id(p.ContentID)).Scan(
		&p.TypeID, &p.Title, &p.PublishedAt, &p.UpdatedAt, &gate.TypeKey, &gate.TypeNamespace, &gate.TypeLabel,
		&gate.SchemaVersion, &gate.FieldPolicyVersion, &gate.LayoutKey, &cover,
		&gate.FeaturedImageWidth, &gate.FeaturedImageHeight, &gate.FeaturedImageMediaType, &gate.FeaturedImageAlt, &gate.FeaturedImageCaption, &gate.Theme.ID, &gate.Theme.Version, &gate.Theme.Digest,
		&gate.SiteTitle, &gate.Tagline,
	)
	if errors.Is(err, sql.ErrNoRows) {
		err = ErrNotFound
	}
	if err != nil {
		return PublicRenderGate{}, PublicPage{}, err
	}
	if effGen, effRef, _, tErr := s.effectiveHostTheme(ctx, tx, p.SiteID, p.HostID); tErr != nil {
		return PublicRenderGate{}, PublicPage{}, tErr
	} else {
		gate.ThemeGeneration = effGen
		if effRef != nil {
			gate.Theme = *effRef
		} else {
			gate.Theme = ThemeReference{}
		}
	}
	gate.FeaturedImageVersionID = cover.UUID
	page := publicPageFromGate(gate)
	if cover.Valid {
		page.FeaturedImageVersionID = &gate.FeaturedImageVersionID
		page.FeaturedImageWidth, page.FeaturedImageHeight = gate.FeaturedImageWidth, gate.FeaturedImageHeight
		page.FeaturedImageMediaType = gate.FeaturedImageMediaType
		page.FeaturedImageAlt, page.FeaturedImageCaption = gate.FeaturedImageAlt, gate.FeaturedImageCaption
	}
	page.Body, err = s.passwordArticleBody(ctx, tx, authorized)
	if err != nil {
		return PublicRenderGate{}, PublicPage{}, err
	}
	page.Fields, err = s.loadThemeFields(ctx, tx, gate)
	if err != nil {
		return PublicRenderGate{}, PublicPage{}, err
	}
	page.Categories, page.Tags, err = s.articleTerms(ctx, tx, p.SiteID, p.ContentID, p.Revision, p.Locale)
	if err != nil {
		return PublicRenderGate{}, PublicPage{}, err
	}
	inline, err := s.loadInlineRenditions(ctx, tx, p.SiteID, p.ContentID, p.Revision)
	if err != nil {
		return PublicRenderGate{}, PublicPage{}, err
	}
	if len(inline) != 0 {
		page.InlineImages = make(map[uuid.UUID]FeaturedRendition)
		for _, block := range content.PublicBlocks(page.Body) {
			if rendition, ok := inline[block.ImageVersionID]; ok {
				page.InlineImages[block.ImageVersionID] = rendition
			}
		}
		for _, version := range content.DesignImages(content.ReadDesign(page.Body)) {
			if rendition, ok := inline[version]; ok {
				page.InlineImages[version] = rendition
			}
		}
	}
	if menu != nil {
		gate.NavigationKey, err = menu(ctx, gate)
		if err != nil {
			return PublicRenderGate{}, PublicPage{}, err
		}
		if gate.NavigationKey != "" {
			if !content.ValidNavigationKey(gate.NavigationKey) {
				return PublicRenderGate{}, PublicPage{}, ErrInvalid
			}
			page.Navigation, err = s.navigationLinks(ctx, tx, p.SiteID, p.HostID, p.Locale, gate.NavigationKey)
			if err != nil {
				return PublicRenderGate{}, PublicPage{}, err
			}
		}
	}
	return gate, page, tx.Commit()
}

func (s *Store) passwordArticleBody(ctx context.Context, tx *sql.Tx, authorized ArticlePasswordGate) (json.RawMessage, error) {
	var body []byte
	err := tx.QueryRowContext(ctx, s.bind(`SELECT body FROM article_revisions WHERE content_id=? AND revision=?`),
		s.id(authorized.ContentID), authorized.Revision).Scan(&body)
	if err != nil {
		return nil, err
	}
	sel := sectionRead{site: authorized.SiteID, locale: authorized.Locale, approveOnly: true, includeRetired: true}
	return content.ExpandSections(body, authorized.ContentID, uuid.Nil, func(pin content.SectionPin) (json.RawMessage, error) {
		fragment, err := s.sectionBody(ctx, tx, sel, pin)
		if errors.Is(err, ErrNotFound) {
			return json.RawMessage(`[]`), nil
		}
		return fragment, err
	})
}

func (s *Store) checkPasswordArticleGate(ctx context.Context, tx *sql.Tx, authorized ArticlePasswordGate) error {
	current, err := s.articlePasswordPolicy(ctx, tx, authorized.SiteID, authorized.HostID, authorized.Path)
	if err != nil {
		return err
	}
	if current != authorized {
		return ErrNotFound
	}
	return nil
}

// PasswordArticleRendition grants bytes only for the requested placement in
// the current protected revision with its current approvals.
func (s *Store) PasswordArticleRendition(ctx context.Context, authorized ArticlePasswordGate, placement string, version uuid.UUID) (FeaturedRendition, error) {
	var join string
	switch placement {
	case "featured":
		join = featuredRenditionJoin
	case "inline":
		join = inlineRenditionJoins
	case "gallery":
		join = galleryDeliveryJoins
	default:
		return FeaturedRendition{}, ErrNotFound
	}
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		return FeaturedRendition{}, err
	}
	defer tx.Rollback()
	if err := s.checkPasswordArticleGate(ctx, tx, authorized); err != nil {
		return FeaturedRendition{}, err
	}
	query := `SELECT f.checksum,f.byte_length,f.width,f.height,f.media_type FROM published_items p` + canonicalPublicationJoins + " " + join +
		` WHERE p.site_id=? AND p.content_id=? AND f.version_id=? LIMIT 1`
	var rendition FeaturedRendition
	err = tx.QueryRowContext(ctx, s.bind(query), s.id(authorized.SiteID), s.id(authorized.ContentID), s.id(version)).
		Scan(&rendition.Checksum, &rendition.Size, &rendition.Width, &rendition.Height, &rendition.MediaType)
	if errors.Is(err, sql.ErrNoRows) {
		return FeaturedRendition{}, ErrNotFound
	}
	if err != nil {
		return FeaturedRendition{}, err
	}
	// The inline index includes images in pinned sections. Confirm that the
	// image survives section approval and block presentation in this snapshot.
	if placement == "inline" {
		body, err := s.passwordArticleBody(ctx, tx, authorized)
		if err != nil {
			return FeaturedRendition{}, err
		}
		if !slices.ContainsFunc(content.PublicBlocks(body), func(block content.Block) bool {
			return block.Type == "image" && block.ImageVersionID == version
		}) {
			return FeaturedRendition{}, ErrNotFound
		}
	}
	if placement == "gallery" {
		const schemaQuery = `SELECT a.type_id,a.schema_version,t.active_schema_version FROM published_items p` + activePublicationJoins + `
			WHERE p.site_id=? AND p.content_id=?`
		item := PublishedItem{SiteID: authorized.SiteID, HostID: authorized.HostID, ContentID: authorized.ContentID,
			Locale: authorized.Locale, Revision: authorized.Revision}
		var retained, active int64
		err := tx.QueryRowContext(ctx, s.bind(schemaQuery), s.id(item.SiteID), s.id(item.ContentID)).Scan(&item.TypeID, &retained, &active)
		if err != nil {
			return FeaturedRendition{}, err
		}
		fields, err := s.loadRevisionThemeFields(ctx, tx, item, retained, active, "password_article_gallery_fields")
		if err != nil {
			return FeaturedRendition{}, err
		}
		if !hasPasswordArticleGalleryImage(fields, content.GalleryImagePath(item.ContentID, version, rendition.MediaType)) {
			return FeaturedRendition{}, ErrNotFound
		}
	}
	return rendition, tx.Commit()
}

func hasPasswordArticleGalleryImage(fields content.ThemeFields, delivery string) bool {
	for _, field := range fields {
		switch values := field.Value.(type) {
		case []content.BlockImage:
			if slices.ContainsFunc(values, func(image content.BlockImage) bool { return image.URL == delivery }) {
				return true
			}
		case []content.ThemeRow:
			for _, row := range values {
				if hasPasswordArticleGalleryImage(row.Fields, delivery) {
					return true
				}
			}
		}
	}
	return false
}
