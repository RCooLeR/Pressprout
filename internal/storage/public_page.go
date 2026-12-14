package storage

import (
	"context"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/builtinmodules"
	"github.com/RCooLeR/Pressprout/internal/content"
)

// PublicPage is the current public article or its canonical redirect target.
// Redirect results omit the article body.
type PublicPage struct {
	PublishedArticle
	SiteProfile
	TypeKey, TypeNamespace, TypeLabel       string
	LayoutKey                               string
	FeaturedImageVersionID                  *uuid.UUID
	FeaturedImageWidth, FeaturedImageHeight int
	FeaturedImageMediaType                  string
	InlineImages                            map[uuid.UUID]FeaturedRendition
	Redirect                                bool
	RedirectStatus                          int
	NoIndex                                 bool
	HasDiscussion                           bool
	IsPostsPage                             bool
	Alternates                              []LanguageAlternate
	Fields                                  content.ThemeFields
	ModuleFields                            map[string]int64
	Navigation                              []content.NavigationLink
	SEOSettings                             content.SiteSEO
	Documentation                           *PublicDocumentationIdentity
	PublicAggregates                        *PublicAggregatePage
	// PageTree and SiteSection are set when the article is placed in the page
	// tree or belongs to a site section (Section in the gate).
	PageTree    *content.PageTreeView
	SiteSection *content.SiteSectionView
	// Section is the gate's resolved placement.
	Section SiteSectionPlacement
	// Modules are the built-in modules that are on (the gate's).
	Modules builtinmodules.Set
	// Categories and Tags are the revision's terms in its language, by label.
	Categories, Tags []content.TermLink
	// FeaturedImageAlt and FeaturedImageCaption are the cover's media library
	// texts in the article's language, empty when unset.
	FeaturedImageAlt, FeaturedImageCaption string
}

// LookupPublicPage reads the selected revision and its eligible language
// alternates in one consistent site and host snapshot.
func (s *Store) LookupPublicPage(ctx context.Context, siteID, hostID uuid.UUID, escapedPath string) (PublicPage, error) {
	_, page, err := s.ReadPublicRender(ctx, siteID, hostID, escapedPath)
	return page, err
}
