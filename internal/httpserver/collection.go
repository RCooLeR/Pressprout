package httpserver

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/address"
	"github.com/RCooLeR/Pressprout/internal/builtinmodules"
	"github.com/RCooLeR/Pressprout/internal/diagnostics"
	"github.com/RCooLeR/Pressprout/internal/i18n"
	"github.com/RCooLeR/Pressprout/internal/rendering"
	"github.com/RCooLeR/Pressprout/internal/seo"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

// Article locale prefixes cannot begin with an underscore.
const collectionPrefix = "/_pressprout/"
const archivePageSize = 20

type collectionReader interface {
	ListPublished(context.Context, storage.ArchiveQuery) ([]storage.PublishedItem, error)
}

type typedCollectionReader interface {
	ListPublishedType(context.Context, storage.ArchiveQuery, string, string) (string, []storage.PublishedItem, error)
}

type currentTheme func(context.Context) (*rendering.Renderer, error)

func collectionURL(origin url.URL, locale, kind string) string {
	link, ok := seo.AbsoluteURL(origin, collectionPrefix+locale+"/"+kind)
	if !ok {
		return ""
	}
	return link.String()
}

func policyGardenPrefix(policy address.Policy) string {
	if len(policy.Garden.Segments) == 0 {
		return ""
	}
	return "/" + strings.Join(policy.Garden.Segments, "/")
}

func gardenCollectionURL(origin url.URL, policy address.Policy, locale, kind string) string {
	link, ok := seo.AbsoluteURL(origin, policyGardenPrefix(policy)+collectionPrefix+locale+"/"+kind)
	if !ok {
		return ""
	}
	return link.String()
}

func siteURL(origin url.URL) string {
	root, _ := seo.AbsoluteURL(origin, "/")
	return root.String()
}

// publicText translates a text the host writes into public pages (internal/i18n/locales).
func publicText(locale, english string) string {
	return i18n.Public.Get(locale, "public", english)
}

func articleArchiveTitle(locale string) string {
	return publicText(locale, "Published articles")
}

func publicTypeLabel(locale, namespace, key, label string) string {
	// The core types' installation labels are English defaults; any other label is authored text.
	if namespace == "core" && (key == "post" && label == "Post" || key == "page" && label == "Page") {
		return publicText(locale, label)
	}
	return label
}

// Archives and feeds read the live publication selection before evaluating a
// validator. Only feeds configured to include text hydrate article bodies.
func (h *publicHandler) serveCollection(ctx context.Context, w http.ResponseWriter, r *http.Request, path string) bool {
	tail, isCollection := strings.CutPrefix(path, collectionPrefix)
	if h.collections == nil || !isCollection {
		return false
	}
	locale, kind, ok := strings.Cut(tail, "/")
	feedKind, feedPath, scoped := strings.Cut(kind, "/")
	scoped = scoped && (feedKind == "feed.rss" || feedKind == "feed.atom")
	typePath, typed := strings.CutPrefix(kind, "archive/")
	archive := kind == "archive" || typed
	if !ok || (kind != "feed.rss" && kind != "feed.atom" && !archive && !scoped) {
		return false
	}
	canonical, err := storage.CanonicalLocale(locale)
	if err != nil || canonical != locale {
		publicError(w, r, http.StatusNotFound)
		return true
	}
	var namespace, key string
	if scoped {
		namespace, key, valid := typeArchiveSegments(feedPath)
		scope := "/" + namespace + "/" + key
		canonical, ok := seo.AbsoluteURL(h.origin, collectionPrefix+locale+"/"+feedKind+scope)
		if !valid || !ok || canonical.EscapedPath() != path {
			publicError(w, r, http.StatusNotFound)
		} else if r.URL.RawQuery != "" || r.URL.ForceQuery {
			publicError(w, r, http.StatusBadRequest)
		} else {
			h.serveScopedFeed(w, r, locale, feedKind, "", nil, scope)
		}
		return true
	}
	var typedReader typedCollectionReader
	if typed {
		typedReader, _ = h.collections.(typedCollectionReader)
		namespace, key, ok = typeArchiveSegments(typePath)
		kind = "archive/" + namespace + "/" + key
		canonical, valid := seo.AbsoluteURL(h.origin, collectionPrefix+locale+"/"+kind)
		if !ok || !valid || canonical.EscapedPath() != path || typedReader == nil {
			publicError(w, r, http.StatusNotFound)
			return true
		}
		// A type whose archive moved to /{locale}/{slug} or was turned off answers here
		// with a permanent redirect or a missing page.
		if current, hasResolver, err := h.typeArchiveByKey(ctx, namespace, key); hasResolver {
			switch {
			case errors.Is(err, storage.ErrNotFound) || errors.Is(err, storage.ErrInvalid):
			case err != nil:
				publicReadError(w, r, err)
				return true
			case !current.Enabled:
				writeNotFound(ctx, w, r, h.theme, locale)
				return true
			case current.Slug != "":
				policy, err := h.addressPolicy(ctx)
				if err != nil {
					publicReadError(w, r, err)
					return true
				}
				redirectToArchive(w, r, typeArchiveURL(h.origin, policy, locale, current))
				return true
			}
		}
	}
	if !archive {
		bases := readPermalinkBases(ctx, h.lookup, h.siteID)
		if bases.FeedBase != "" {
			if policy, err := h.addressPolicy(ctx); err == nil {
				redirectToArchive(w, r, cleanFeedURL(h.origin, policy, bases, locale, kind))
				return true
			}
		}
	}
	policy := h.addressPolicyOrDefault(ctx)
	return h.serveArchive(ctx, w, r, locale, kind, archive, typed, false, namespace, key, typedReader, gardenCollectionURL(h.origin, policy, locale, kind), "", nil)
}

// serveArchive lists the general archive, a feed, or a type's archive at canonicalURL;
// home marks the general archive served as a language's home page.
func (h *publicHandler) serveArchive(ctx context.Context, w http.ResponseWriter, r *http.Request, locale, kind string, archive, typed, home bool,
	namespace, key string, typedReader typedCollectionReader, canonicalURL, archiveSlug string, attached *attachedArchivePage) bool {
	pageQuery := r.URL.RawQuery
	if typed {
		pageQuery, _ = splitCampaignQuery(pageQuery, maxTypedArchiveQueryBytes)
	} else if archive {
		pageQuery, _ = campaignQuery(pageQuery)
	}
	stickyFirst := kind == "archive"
	var filters map[string]string
	var after *storage.ArchiveCursor
	var ok bool
	if typed {
		filters, after, ok = readTypedArchiveQuery(pageQuery)
	} else {
		after, ok = readArchiveCursorWithOrder(pageQuery, archive, stickyFirst)
	}
	if !ok || r.URL.ForceQuery {
		publicError(w, r, http.StatusBadRequest)
		return true
	}
	if !archive {
		h.serveArticleFeed(w, r, locale, kind)
		return true
	}
	pageSize, profile, err := hostArchivePresentation(ctx, h.collections, h.siteID, h.hostID, locale)
	if err != nil {
		publicReadError(w, r, err)
		return true
	}
	query := storage.ArchiveQuery{
		SiteID: h.siteID, HostID: h.hostID, Locale: locale, Limit: pageSize + 1, After: after, StickyFirst: stickyFirst,
		ChoiceFilters: filters, ArchiveSlug: archiveSlug, AttachedPage: attached != nil,
	}
	var rows []storage.PublishedItem
	var label string
	if typed {
		label, rows, err = typedReader.ListPublishedType(ctx, query, namespace, key)
	} else {
		rows, err = h.collections.ListPublished(ctx, query)
	}
	if err != nil {
		switch {
		case typed && errors.Is(err, storage.ErrNotFound) && !errors.Is(err, storage.ErrInvalid):
			if attached == nil {
				writeNotFound(ctx, w, r, h.theme, locale)
				return true
			}
			rows = nil
		default:
			publicReadError(w, r, err)
			return true
		}
	}
	bases := readPermalinkBases(ctx, h.lookup, h.siteID)
	policy := h.addressPolicyOrDefault(ctx)
	rssURL := gardenCollectionURL(h.origin, policy, locale, "feed.rss")
	atomURL := gardenCollectionURL(h.origin, policy, locale, "feed.atom")
	if bases.FeedBase != "" {
		if p, err := h.addressPolicy(ctx); err == nil {
			rssURL = cleanFeedURL(h.origin, p, bases, locale, "feed.rss")
			atomURL = cleanFeedURL(h.origin, p, bases, locale, "feed.atom")
		}
	}
	page := rendering.ArchivePage{Modules: builtinmodules.FromContext(ctx),
		Locale: locale, Title: articleArchiveTitle(locale), NextLabel: publicText(locale, "Older articles"),
		SiteTitle: profile.SiteTitle, Tagline: profile.Tagline, SiteURL: siteURL(h.origin),
		EmptyLabel:   publicText(locale, "No published articles yet."),
		CanonicalURL: canonicalURL, BaseURL: canonicalURL, ChoiceFilters: filters,
		RSS:  rssURL,
		Atom: atomURL,
	}
	if typed {
		page.Namespace, page.TypeKey = namespace, key
		page.Title += ": " + publicTypeLabel(locale, namespace, key, label)
		page.RSS = gardenCollectionURL(h.origin, policy, locale, "feed.rss/"+namespace+"/"+key)
		page.Atom = gardenCollectionURL(h.origin, policy, locale, "feed.atom/"+namespace+"/"+key)
	} else {
		if page.SiteTitle != "" {
			page.Title = page.SiteTitle
		}
		page.Description = page.Tagline
		page.ShowTagline = true
	}
	theme := h.theme
	nextQuery := make(url.Values, len(filters)+1)
	for name, value := range filters {
		nextQuery.Set(name, value)
	}
	if typed {
		if after != nil {
			nextQuery.Set("after", r.URL.Query().Get("after"))
		}
		pageQuery = nextQuery.Encode()
		if len(filters) > 0 && (after != nil || attached == nil || len(filters) != 1 || filters[attached.binding.IndexFilter] == "") {
			page.NoIndex = true
			pageQuery = ""
		}
	}
	if len(rows) > pageSize {
		rows = rows[:pageSize]
		nextQuery.Set("after", encodeArchiveCursorWithOrder(rows[len(rows)-1], stickyFirst))
		page.Next = page.BaseURL + "?" + nextQuery.Encode()
	}
	if attached != nil {
		if err := h.presentAttachedArchive(ctx, &page, attached.page, pageQuery); err != nil {
			publicReadError(w, r, err)
			return true
		}
		theme = func(context.Context) (*rendering.Renderer, error) { return attached.theme, nil }
	}
	page.Items = h.publicArchiveItems(ctx, rows)
	if !typed && page.Modules.On(builtinmodules.Discussion) {
		// Both comment subscriptions belong to the general archive.
		localLabel := i18n.Public.Format(locale, "public", "Recent comments ({language})", map[string]string{"language": locale})
		allLabel := publicText(locale, "Recent comments (all languages)")
		prefix := policyGardenPrefix(policy)
		page.CommentFeeds = []rendering.ArchiveFeedLink{
			{URL: discussionCollectionFeedURLInGarden(h.origin, prefix, locale), Label: localLabel},
			{URL: discussionCollectionFeedURLInGarden(h.origin, prefix, ""), Label: allLabel},
		}
	}
	if h.search != nil {
		archiveSearchLinkWithPolicy(&page, h.origin, policy)
	}
	if writeArchive(ctx, w, r, theme, h.navigation, page, pageQuery) {
		listing, ref := storage.ListingArchive, ""
		switch {
		case typed:
			listing, ref = storage.ListingType, namespace+"/"+key
		case home:
			listing = storage.ListingHome
		}
		h.countListing(r, listing, ref, locale)
	}
	return true
}

func typeArchiveSegments(path string) (string, string, bool) {
	namespace, key, found := strings.Cut(path, "/")
	if !found || len(namespace) > 3*64 || len(key) > 3*64 {
		return "", "", false
	}
	namespace, namespaceErr := url.PathUnescape(namespace)
	key, keyErr := url.PathUnescape(key)
	return namespace, key, namespaceErr == nil && keyErr == nil &&
		namespace != "" && len(namespace) <= 64 && key != "" && len(key) <= 64 && !strings.ContainsAny(namespace+key, "/\\")
}

func (h *publicHandler) publicArchiveItems(ctx context.Context, rows []storage.PublishedItem) []rendering.ArchiveItem {
	return publicArchiveItemsWithPolicy(h.origin, h.addressPolicyOrDefault(ctx), rows, h.omitArticleImages)
}

func publicArchiveItems(origin url.URL, rows []storage.PublishedItem, omitImages bool) []rendering.ArchiveItem {
	return publicArchiveItemsWithPolicy(origin, englishOnly.AddressPolicy(false), rows, omitImages)
}

func publicArchiveItemsWithPolicy(origin url.URL, policy address.Policy, rows []storage.PublishedItem, omitImages bool) []rendering.ArchiveItem {
	items := archiveItemsWithPolicy(origin, policy, rows)
	if omitImages {
		for i := range items {
			items[i].FeaturedImageURL = ""
			items[i].FeaturedImageWidth, items[i].FeaturedImageHeight = 0, 0
			items[i].FeaturedImageAlt, items[i].FeaturedImageCaption = "", ""
			items[i].Fields.SetGalleryDelivery(nil)
		}
	}
	return items
}

func archiveItems(origin url.URL, rows []storage.PublishedItem) []rendering.ArchiveItem {
	return archiveItemsWithPolicy(origin, englishOnly.AddressPolicy(false), rows)
}

func archiveItemsWithPolicy(origin url.URL, policy address.Policy, rows []storage.PublishedItem) []rendering.ArchiveItem {
	items := make([]rendering.ArchiveItem, 0, len(rows))
	for _, row := range rows {
		link, ok := policy.PublicURL(origin, row.Path)
		if ok {
			item := rendering.ArchiveItem{
				Title: row.Title, URL: link.String(), ID: "urn:uuid:" + row.ContentID.String(), PublishedAt: row.PublishedAt, UpdatedAt: row.UpdatedAt, Excerpt: row.Excerpt, Sticky: row.Sticky,
			}
			if row.PublishedCard != nil {
				item.FeaturedImageURL = row.FeaturedImageURL
				item.FeaturedImageWidth, item.FeaturedImageHeight = row.FeaturedImageWidth, row.FeaturedImageHeight
				item.FeaturedImageAlt, item.FeaturedImageCaption = row.FeaturedImageAlt, row.FeaturedImageCaption
				item.Fields = row.Fields
			}
			items = append(items, item)
		}
	}
	return items
}

// Callers choose which route parameters belong in the canonical URL.
func archiveCanonicalURL(base, pageQuery string) string {
	if pageQuery != "" {
		return base + "?" + pageQuery
	}
	return base
}

// writeArchive renders a listing page and reports whether it answered with the
// page (200, or 304 for an unchanged one) rather than an error.
func writeArchive(ctx context.Context, w http.ResponseWriter, r *http.Request, current currentTheme, navigation hostNavigation, page rendering.ArchivePage, pageQuery string) bool {
	if r.URL.Query().Has("after") {
		page.Newest = page.CanonicalURL
		page.NewestLabel = publicText(page.Locale, "Newest articles")
		if len(page.ChoiceFilters) > 0 {
			filters := make(url.Values, len(page.ChoiceFilters))
			for name, value := range page.ChoiceFilters {
				filters.Set(name, value)
			}
			page.Newest += "?" + filters.Encode()
		}
	}
	// Next is already resolved against the query-free archive URL.
	page.CanonicalURL = archiveCanonicalURL(page.CanonicalURL, pageQuery)
	theme, err := current(ctx)
	if err != nil || theme == nil {
		publicError(w, r, http.StatusServiceUnavailable)
		return false
	}
	name := theme.ArchiveTemplateName(page)
	page.Navigation, err = navigation.links(ctx, page.Locale, theme.NavigationMenu(name))
	if err == nil {
		page.Dates, err = navigation.dates(ctx)
	}
	if err == nil {
		page.SiteMeta, err = navigation.siteMeta(ctx)
	}
	if err == nil && page.SiteSection == nil {
		page.SiteSection, err = navigation.gardenLook(ctx, page.Locale)
	}
	if err != nil {
		publicReadError(w, r, err)
		return false
	}
	// Rendering buffers up to the renderer's output bound before sending headers.
	// A template failure must never expose a partial page or a validator.
	var body bytes.Buffer
	started := time.Now()
	err = theme.RenderArchive(&body, withArchiveConsent(page, publicConsentSlot(consentEligibleRequest(r))))
	if capture := diagnostics.FromContext(ctx); capture != nil {
		traceTemplate(capture, time.Since(started), theme, page.Locale, theme.ArchiveLookup(page))
	}
	if err != nil {
		publicError(w, r, http.StatusInternalServerError)
		return false
	}
	if page.Robots != "" {
		w.Header().Set("X-Robots-Tag", page.Robots)
	} else if page.NoIndex {
		w.Header().Set("X-Robots-Tag", "noindex, follow")
	}
	addPublicAnnouncements(&body, r, page.Locale)
	writeCollection(w, r, page.Locale, "text/html; charset=utf-8", body.Bytes())
	return true
}

func defaultCurrentTheme() (currentTheme, error) {
	theme, err := rendering.Load("")
	if err != nil {
		return nil, err
	}
	return func(context.Context) (*rendering.Renderer, error) { return theme, nil }, nil
}

var cursorEncoding = base64.RawURLEncoding.Strict()

func encodeArchiveCursor(item storage.PublishedItem) string {
	return encodeArchiveCursorWithOrder(item, false)
}

func encodeArchiveCursorWithOrder(item storage.PublishedItem, stickyFirst bool) string {
	var raw [25]byte
	cursor := raw[1:]
	binary.BigEndian.PutUint64(cursor[:8], uint64(item.PublishedAt.UnixMicro()))
	copy(cursor[8:], item.ContentID[:])
	if stickyFirst && item.Sticky {
		raw[0] = 1
		cursor = raw[:]
	}
	return cursorEncoding.EncodeToString(cursor)
}

func readArchiveCursor(query string, archive bool) (*storage.ArchiveCursor, bool) {
	return readArchiveCursorWithOrder(query, archive, false)
}

func readArchiveCursorWithOrder(query string, archive, stickyFirst bool) (*storage.ArchiveCursor, bool) {
	if query == "" {
		return nil, true
	}
	token, found := strings.CutPrefix(query, "after=")
	if !archive || !found || (len(token) != cursorEncoding.EncodedLen(24) &&
		(!stickyFirst || len(token) != cursorEncoding.EncodedLen(25))) {
		return nil, false
	}
	raw, err := cursorEncoding.DecodeString(token)
	if err != nil {
		return nil, false
	}
	var sticky bool
	if len(raw) == 25 && stickyFirst {
		if raw[0] != 1 {
			return nil, false
		}
		sticky, raw = true, raw[1:]
	}
	if len(raw) != 24 {
		return nil, false
	}
	cursor := storage.ArchiveCursor{PublishedAt: time.UnixMicro(int64(binary.BigEndian.Uint64(raw[:8]))).UTC(), ContentID: uuid.UUID(raw[8:]), Sticky: sticky}
	return &cursor, cursor.Valid()
}

func writeCollection(w http.ResponseWriter, r *http.Request, locale, contentType string, body []byte) {
	w.Header().Set("Content-Type", contentType)
	w.Header().Set("Content-Language", locale)
	if cacheBypass(r) == "" {
		// A theme may omit the generated head. A changed indexing policy
		// still needs a fresh response even if the rendered bytes match.
		digest := sha256.New()
		fmt.Fprintln(digest, w.Header().Get("X-Robots-Tag"))
		digest.Write(body)
		etag := fmt.Sprintf(`"%x"`, digest.Sum(nil))
		w.Header().Set("Cache-Control", "no-cache")
		w.Header().Set("ETag", etag)
		if matchesETag(r.Header.Values("If-None-Match"), etag) {
			w.WriteHeader(http.StatusNotModified)
			return
		}
	}
	w.Header().Set("Content-Length", strconv.Itoa(len(body)))
	w.WriteHeader(http.StatusOK)
	if r.Method == http.MethodGet {
		w.Write(body)
	}
}
