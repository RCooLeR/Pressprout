package httpserver

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	jsonv2 "encoding/json/v2"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"net/url"
	"strings"

	"github.com/RCooLeR/Pressprout/internal/address"
	"github.com/RCooLeR/Pressprout/internal/content"
	"github.com/RCooLeR/Pressprout/internal/rendering"
	"github.com/RCooLeR/Pressprout/internal/storage"
	"github.com/google/uuid"
)

type publicTypeCollectionReader interface {
	ReadPublishedTypeCollection(context.Context, storage.ArchiveQuery, string, string) (storage.PublicTypeCollection, error)
}

// SetCollectionThemes resolves the same immutable theme release as the native
// article route. Development hosts may resolve their current local theme.
func (a *ContentAPI) SetCollectionThemes(resolve func(context.Context, *storage.ThemeReference) (*rendering.Renderer, error)) {
	a.collectionTheme = resolve
}

type contentAPICollectionCard struct {
	contentAPIItem
	Sticky        bool                       `json:"sticky"`
	Fields        map[string]contentAPIField `json:"fields"`
	FeaturedImage *contentAPIImage           `json:"featured_image,omitempty"`
}
type contentAPICollection struct {
	Name        string                        `json:"name"`
	Kind        string                        `json:"kind"`
	Type        contentAPIType                `json:"type"`
	Items       []contentAPICollectionCard    `json:"items"`
	Choices     []storage.PublicArchiveChoice `json:"choices"`
	Filters     map[string]string             `json:"filters"`
	IndexFilter string                        `json:"index_filter,omitempty"`
	Next        string                        `json:"next_cursor,omitempty"`
	URL         string                        `json:"url"`
}
type contentAPICollections struct {
	ContentID    uuid.UUID              `json:"content_id"`
	Locale       string                 `json:"locale"`
	CanonicalURL string                 `json:"canonical_url"`
	Collections  []contentAPICollection `json:"collections"`
}
type publicCollectionCursor struct {
	Version  int                   `json:"v"`
	Scope    string                `json:"s"`
	Position storage.ArchiveCursor `json:"position"`
	Policy   int64                 `json:"policy"`
	PageSize int                   `json:"page_size"`
}
type collectionProjection struct {
	Data           contentAPICollections
	Scope          string
	Redirect       string
	RedirectStatus int
}

func (a *ContentAPI) collectionsURL(path, name string) string {
	return a.collectionsURLWithPolicy(address.Policy{}, path, name)
}
func (a *ContentAPI) collectionsURLWithPolicy(policy address.Policy, path, name string) string {
	values := url.Values{"path": {a.publicEscapedPath(policy, path)}}
	if name != "" {
		values.Set("name", name)
	}
	return a.absoluteInGarden(policy, ContentAPIPath+"/content/collections") + "?" + values.Encode()
}
func collectionIdentity(value any) (string, error) {
	raw, err := json.Marshal(value)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("%x", sha256.Sum256(raw)), nil
}
func (a *ContentAPI) collectionCards(rows []storage.PublishedItem, typ contentAPIType) []contentAPICollectionCard {
	return a.collectionCardsWithPolicy(address.Policy{}, rows, typ)
}
func (a *ContentAPI) collectionCardsWithPolicy(policy address.Policy, rows []storage.PublishedItem, typ contentAPIType) []contentAPICollectionCard {
	result := make([]contentAPICollectionCard, 0, len(rows))
	for _, row := range rows {
		item := contentAPICollectionCard{contentAPIItem: a.summary(policy, row, typ), Sticky: row.Sticky, Fields: map[string]contentAPIField{}}
		if row.PublishedCard != nil {
			item.Fields = a.fields(row.Fields)
			item.FeaturedImage = a.image(content.BlockImage{URL: row.FeaturedImageURL, Width: row.FeaturedImageWidth, Height: row.FeaturedImageHeight})
		}
		result = append(result, item)
	}
	return result
}
func decodeCollectionCursor(token, scope string, sticky bool) (*publicCollectionCursor, error) {
	if token == "" {
		return nil, nil
	}
	if len(token) > 1024 {
		return nil, storage.ErrInvalid
	}
	raw, err := base64.RawURLEncoding.Strict().DecodeString(token)
	var cursor publicCollectionCursor
	if err != nil || jsonv2.Unmarshal(raw, &cursor, jsonv2.RejectUnknownMembers(true)) != nil ||
		cursor.Version != 1 || cursor.Scope != scope || !cursor.Position.Valid() ||
		!sticky && cursor.Position.Sticky || cursor.Policy < 0 || cursor.PageSize < 1 || cursor.PageSize > content.MaxArchivePageSize {
		return nil, storage.ErrInvalid
	}
	return &cursor, nil
}
func encodeCollectionCursor(scope string, row storage.PublishedItem, policy int64, size int, sticky bool) string {
	raw, _ := json.Marshal(publicCollectionCursor{Version: 1, Scope: scope,
		Position: storage.ArchiveCursor{PublishedAt: row.PublishedAt.UTC(), ContentID: row.ContentID, Sticky: sticky && row.Sticky},
		Policy:   policy, PageSize: size})
	return base64.RawURLEncoding.EncodeToString(raw)
}

// readCollections uses native readers, then constructs an explicit public DTO.
// It never marshals a raw page, field definition or revision.
func (a *ContentAPI) readCollections(ctx context.Context, values url.Values, epoch uuid.UUID) (collectionProjection, error) {
	target, name := values.Get("path"), values.Get("name")
	if !strings.HasPrefix(target, "/") || strings.HasPrefix(target, "//") || len(target) > maxContentPathBytes || strings.ContainsAny(target, "?#\\") ||
		name != "" && !content.ValidLayoutKey(name) {
		return collectionProjection{}, storage.ErrInvalid
	}
	addrPolicy, _ := a.addressPolicy(ctx)
	lookupTarget := a.resolveRequestTarget(addrPolicy, target)
	gate, page, err := a.reader.ReadPublicContent(ctx, a.site, a.host, lookupTarget)
	if err != nil {
		return collectionProjection{}, err
	}
	result := collectionProjection{Data: contentAPICollections{ContentID: page.ContentID, Locale: page.Locale,
		CanonicalURL: a.publicURL(addrPolicy, page.Path), Collections: []contentAPICollection{}}}
	if page.ContentID == uuid.Nil || result.Data.CanonicalURL == "" {
		return collectionProjection{}, storage.ErrNotFound
	}
	canonicalEscaped := a.publicEscapedPath(addrPolicy, page.Path)
	if gate.Redirect || canonicalEscaped != target {
		redirected := maps.Clone(values)
		redirected.Set("path", canonicalEscaped)
		result.Redirect = a.absoluteInGarden(addrPolicy, ContentAPIPath+"/content/collections") + "?" + redirected.Encode()
		result.RedirectStatus = gate.RedirectStatus
		if !storage.ValidArticleRedirectStatus(result.RedirectStatus) {
			result.RedirectStatus = http.StatusPermanentRedirect
		}
		result.Scope, err = collectionIdentity(struct {
			Gate  storage.PublicRenderGate
			Epoch uuid.UUID
		}{gate, epoch})
		return result, err
	}
	filters := map[string]string{}
	for key, entries := range values {
		if field, ok := strings.CutPrefix(key, "filter."); ok {
			if !validArchiveChoiceKey(field) || !content.ValidArchiveChoice(entries[0]) {
				return collectionProjection{}, storage.ErrInvalid
			}
			filters[field] = entries[0]
		}
	}
	if len(filters) > content.MaxArchiveChoiceFilters {
		return collectionProjection{}, storage.ErrInvalid
	}
	var theme *rendering.Renderer
	if a.collectionTheme != nil {
		var ref *storage.ThemeReference
		if gate.Theme.ID != "" {
			selected := gate.Theme
			ref = &selected
		}
		theme, err = a.collectionTheme(ctx, ref)
		if err != nil {
			return collectionProjection{}, err
		}
		if theme == nil {
			return collectionProjection{}, storage.ErrNotFound
		}
	}
	var binding rendering.ArchivePageBinding
	attached := false
	var named []rendering.NamedCollection
	if theme != nil {
		if page.TypeNamespace == "core" && page.TypeKey == "page" {
			binding, attached = theme.ArchivePageBinding(page.LayoutKey)
		}
		named = theme.CollectionsFor(theme.ArticleTemplateName(page.ContentID, page.TypeKey, page.LayoutKey, page.Section.Layout))
	}
	scope, err := collectionIdentity(struct {
		Site, Host, Epoch uuid.UUID
		Gate              storage.PublicRenderGate
		Binding           rendering.ArchivePageBinding
		Queries           []rendering.NamedCollection
		Filters           map[string]string
	}{a.site, a.host, epoch, gate, binding, named, filters})
	if err != nil {
		return collectionProjection{}, err
	}
	result.Scope = scope
	if page.IsPostsPage || attached {
		kind, selected := "archive", "archive"
		if page.IsPostsPage {
			kind, selected = "posts", "posts"
		}
		if name != "" && name != selected {
			return collectionProjection{}, storage.ErrNotFound
		}
		if kind == "posts" && len(filters) != 0 {
			return collectionProjection{}, storage.ErrInvalid
		}
		cursor, err := decodeCollectionCursor(values.Get("after"), scope, kind == "posts")
		if err != nil {
			return collectionProjection{}, err
		}
		var after *storage.ArchiveCursor
		if cursor != nil {
			after = &cursor.Position
		}
		entry := contentAPICollection{Name: selected, Kind: kind, Choices: []storage.PublicArchiveChoice{}, Filters: filters, URL: a.collectionsURLWithPolicy(addrPolicy, page.Path, selected)}
		var rows []storage.PublishedItem
		var policy int64
		var size int
		if kind == "posts" {
			reader, ok := a.reader.(postsPageReader)
			if !ok {
				return collectionProjection{}, storage.ErrNotFound
			}
			posts, err := reader.ReadPostsPage(ctx, a.site, a.host, lookupTarget, after)
			if err != nil {
				return collectionProjection{}, err
			}
			if posts.Page.ContentID != page.ContentID || posts.Page.Locale != page.Locale || posts.Page.Path != page.Path ||
				posts.Page.Revision != page.Revision || posts.Page.Generation != page.Generation {
				return collectionProjection{}, errors.New("posts page changed during collection read")
			}
			size, rows = posts.PostsPerPage, posts.Items
			entry.Type = apiType("core", "post", publicTypeLabel(page.Locale, "core", "post", "Post"))
		} else {
			reader, ok := a.reader.(publicTypeCollectionReader)
			if !ok {
				return collectionProjection{}, storage.ErrNotFound
			}
			size, _, err = hostArchivePresentation(ctx, a.reader, a.site, a.host, page.Locale)
			if err != nil {
				return collectionProjection{}, err
			}
			collection, err := reader.ReadPublishedTypeCollection(ctx, storage.ArchiveQuery{
				SiteID: a.site, HostID: a.host, Locale: page.Locale, Limit: size + 1, After: after, ChoiceFilters: filters, AttachedPage: true, PublicAPIOnly: true,
			}, binding.Namespace, binding.Type)
			if err != nil {
				return collectionProjection{}, err
			}
			rows, policy = collection.Items, collection.Policy
			entry.Choices = collectionChoices(collection.Choices)
			for _, choice := range entry.Choices {
				if choice.Key == binding.IndexFilter {
					entry.IndexFilter = binding.IndexFilter
					break
				}
			}
			entry.Type = apiType(binding.Namespace, binding.Type, publicTypeLabel(page.Locale, binding.Namespace, binding.Type, collection.Label))
		}
		if size < 1 || size > content.MaxArchivePageSize || len(rows) > size+1 {
			return collectionProjection{}, errors.New("invalid public collection bound")
		}
		if cursor != nil && (cursor.Policy != policy || cursor.PageSize != size) {
			return collectionProjection{}, storage.ErrInvalid
		}
		if len(rows) > size {
			rows = rows[:size]
			entry.Next = encodeCollectionCursor(scope, rows[len(rows)-1], policy, size, kind == "posts")
		}
		link, err := url.Parse(entry.URL)
		if err != nil {
			return collectionProjection{}, err
		}
		query := link.Query()
		for key, value := range filters {
			query.Set("filter."+key, value)
		}
		link.RawQuery = query.Encode()
		entry.URL = link.String()
		entry.Items = a.collectionCardsWithPolicy(addrPolicy, rows, entry.Type)
		result.Data.Collections = append(result.Data.Collections, entry)
		type identity struct {
			ID                   uuid.UUID
			Revision, Generation int64
		}
		identities := make([]identity, 0, len(rows))
		for _, row := range rows {
			identities = append(identities, identity{row.ContentID, row.Revision, row.Generation})
		}
		result.Scope, err = collectionIdentity(struct {
			Scope  string
			Policy int64
			Size   int
			Rows   []identity
		}{scope, policy, size, identities})
		return result, err
	}
	if len(filters) != 0 || values.Has("after") {
		return collectionProjection{}, storage.ErrInvalid
	}
	reader, ok := a.reader.(typedCollectionReader)
	if !ok && len(named) != 0 {
		return collectionProjection{}, storage.ErrNotFound
	}
	for _, query := range named {
		if name != "" && name != query.Name {
			continue
		}
		label, rows, available, err := readArticleCollection(ctx, reader, a.site, a.host, page, query, true)
		if err != nil {
			return collectionProjection{}, err
		}
		if !available {
			continue
		}
		typ := apiType(query.Namespace, query.Type, publicTypeLabel(page.Locale, query.Namespace, query.Type, label))
		result.Data.Collections = append(result.Data.Collections, contentAPICollection{
			Name: query.Name, Kind: "related", Type: typ, Items: a.collectionCardsWithPolicy(addrPolicy, rows, typ), Choices: []storage.PublicArchiveChoice{},
			Filters: map[string]string{}, URL: a.collectionsURLWithPolicy(addrPolicy, page.Path, query.Name),
		})
	}
	if name != "" && len(result.Data.Collections) == 0 {
		return collectionProjection{}, storage.ErrNotFound
	}
	return result, nil
}

// Only offer selectors that can round-trip through the reader. Preserve
// editorial options and the reader's snapshot for the independent recheck.
func collectionChoices(choices []storage.PublicArchiveChoice) []storage.PublicArchiveChoice {
	result := make([]storage.PublicArchiveChoice, 0, len(choices))
	for _, choice := range choices {
		if !validArchiveChoiceKey(choice.Key) {
			continue
		}
		options := make([]storage.FieldChoice, 0, len(choice.Options))
		for _, option := range choice.Options {
			if content.ValidArchiveChoice(option.Value) {
				options = append(options, option)
			}
		}
		if len(options) != 0 {
			choice.Options = options
			result = append(result, choice)
		}
	}
	return result
}

func (a *ContentAPI) serveCollections(ctx context.Context, w http.ResponseWriter, r *http.Request, values url.Values, epoch uuid.UUID) {
	first, err := a.readCollections(ctx, values, epoch)
	if err != nil {
		a.failure(w, r, err)
		return
	}
	var body contentAPIBuffer
	if err = jsonv2.MarshalWrite(&body, first.Data, jsonv2.Deterministic(true)); err != nil {
		a.problem(w, r, 503)
		return
	}
	// Re-read the route, theme declarations, choices and complete selected page
	// after serialization, before releasing a validator or response bytes.
	currentEpoch, err := a.reader.RuntimeEpoch(ctx)
	if err != nil || currentEpoch != epoch {
		a.problem(w, r, 503)
		return
	}
	second, err := a.readCollections(ctx, values, epoch)
	if err != nil {
		a.failure(w, r, err)
		return
	}
	var latest contentAPIBuffer
	if err = jsonv2.MarshalWrite(&latest, second.Data, jsonv2.Deterministic(true)); err != nil ||
		first.Scope != second.Scope || first.Redirect != second.Redirect || first.RedirectStatus != second.RedirectStatus ||
		!bytes.Equal(body.Bytes(), latest.Bytes()) {
		a.problem(w, r, 503)
		return
	}
	currentEpoch, err = a.reader.RuntimeEpoch(ctx)
	if err != nil || currentEpoch != epoch {
		a.problem(w, r, 503)
		return
	}
	if first.Redirect != "" {
		w.Header().Set("Location", first.Redirect)
		w.WriteHeader(first.RedirectStatus)
		return
	}
	a.writeScoped(w, r, body.Bytes(), first.Data.Locale, epoch, "collections/"+first.Scope)
}
