package httpserver

import (
	"context"
	"net/url"
	"strconv"
	"time"

	"github.com/RCooLeR/Pressprout/internal/address"
	"github.com/RCooLeR/Pressprout/internal/content"
	"github.com/RCooLeR/Pressprout/internal/rendering"
	"github.com/RCooLeR/Pressprout/internal/seo"
	"github.com/RCooLeR/Pressprout/internal/storage"
	"github.com/google/uuid"
)

type contentAPIType struct {
	Namespace string `json:"namespace"`
	Key       string `json:"key"`
	Label     string `json:"label"`
	Selector  string `json:"selector"`
}
type contentAPIItem struct {
	ID            uuid.UUID                `json:"id"`
	Locale        string                   `json:"locale"`
	Type          contentAPIType           `json:"type"`
	Title         string                   `json:"title"`
	Excerpt       string                   `json:"excerpt"`
	CanonicalURL  string                   `json:"canonical_url"`
	DetailURL     string                   `json:"detail_url"`
	MarkdownURL   string                   `json:"markdown_url"`
	PublishedAt   time.Time                `json:"published_at"`
	UpdatedAt     time.Time                `json:"updated_at"`
	Documentation *contentAPIDocumentation `json:"documentation,omitempty"`
}

type contentAPIDocumentation struct {
	SoftwareRelease string `json:"software_release"`
	TopicID         string `json:"topic_id"`
	Development     bool   `json:"development"`
}

func apiDocumentation(identity *storage.PublicDocumentationIdentity) *contentAPIDocumentation {
	if identity == nil {
		return nil
	}
	return &contentAPIDocumentation{SoftwareRelease: identity.SoftwareRelease, TopicID: identity.TopicID, Development: identity.SoftwareRelease == "next"}
}

type contentAPIDetail struct {
	CollectionsURL string `json:"collections_url,omitempty"`
	contentAPIItem
	Body          contentAPIBody             `json:"body"`
	Fields        map[string]contentAPIField `json:"fields"`
	FeaturedImage *contentAPIImage           `json:"featured_image,omitempty"`
	Translations  []contentAPITranslation    `json:"translations"`
	NoIndex       bool                       `json:"noindex"`
	PostsPage     bool                       `json:"posts_page"`
}
type contentAPITranslation struct {
	Locale string `json:"locale"`
	URL    string `json:"url"`
}
type contentAPIBody struct {
	Format     string            `json:"format"`
	Version    int               `json:"version"`
	Blocks     []contentAPIBlock `json:"blocks"`
	Incomplete bool              `json:"incomplete"`
}
type contentAPIImage struct {
	URL      string                 `json:"url"`
	Width    int                    `json:"width"`
	Height   int                    `json:"height"`
	Variants []content.ImageVariant `json:"variants,omitempty"`
	SrcSet   string                 `json:"srcset,omitempty"`
}
type contentAPIVideo struct {
	URL        string                `json:"url"`
	Width      int                   `json:"width"`
	Height     int                   `json:"height"`
	DurationMS int64                 `json:"duration_ms"`
	PosterURL  string                `json:"poster_url,omitempty"`
	Subtitles  []contentAPISubtitles `json:"subtitles"`
}
type contentAPISubtitles struct {
	Kind   string `json:"kind,omitempty"`
	URL    string `json:"url"`
	Locale string `json:"locale"`
	Label  string `json:"label"`
}
type contentAPIRun struct {
	Text        string `json:"text"`
	Href        string `json:"href,omitempty"`
	Break       bool   `json:"break,omitzero"`
	Bold        bool   `json:"bold,omitzero"`
	Italic      bool   `json:"italic,omitzero"`
	Strike      bool   `json:"strike,omitzero"`
	Code        bool   `json:"code,omitzero"`
	Superscript bool   `json:"superscript,omitzero"`
	Subscript   bool   `json:"subscript,omitzero"`
	Target      string `json:"target,omitempty"`
	Rel         string `json:"rel,omitempty"`
}
type contentAPIList struct {
	Ordered  bool                 `json:"ordered"`
	Start    *int32               `json:"start,omitempty"`
	Reversed bool                 `json:"reversed,omitzero"`
	Type     string               `json:"type,omitempty"`
	Items    []contentAPIListItem `json:"items"`
}
type contentAPIListItem struct {
	Runs []contentAPIRun `json:"runs"`
	List *contentAPIList `json:"list,omitempty"`
}
type contentAPIBlock struct {
	Type       string                               `json:"type"`
	Aggregate  *content.PublicAggregatePresentation `json:"aggregate,omitempty"`
	Text       string                               `json:"text,omitempty"`
	Level      int                                  `json:"level,omitzero"`
	Paragraphs [][]contentAPIRun                    `json:"paragraphs,omitempty"`
	List       *contentAPIList                      `json:"list,omitempty"`
	Image      *contentAPIImage                     `json:"image,omitempty"`
	Alt        string                               `json:"alt,omitempty"`
	Caption    string                               `json:"caption,omitempty"`
	Decorative bool                                 `json:"decorative,omitzero"`
	Row        *contentAPIRow                       `json:"row,omitempty"`
}
type contentAPIField struct {
	Kind   string `json:"kind"`
	State  string `json:"state"`
	Format string `json:"format,omitempty"`
	Value  any    `json:"value"`
}
type contentAPIRow struct {
	Layout string                     `json:"layout"`
	Fields map[string]contentAPIField `json:"fields"`
	Order  []string                   `json:"order"`
}
type contentAPIPrice struct {
	Amount   string `json:"amount"`
	Currency string `json:"currency"`
}
type contentAPILink struct {
	Title  string `json:"title"`
	URL    string `json:"url"`
	Locale string `json:"locale,omitempty"`
}

func (a *ContentAPI) addressPolicy(ctx context.Context) (address.Policy, storage.PermalinkBases) {
	bases := readPermalinkBases(ctx, a.reader, a.site)
	if policy, ok, err := readAddressPolicy(ctx, []any{a.reader}, a.site, a.host); ok && err == nil {
		return policy, bases
	}
	layout, err := a.reader.PublicContentLocales(ctx, a.site, a.host)
	if err != nil {
		return address.Policy{TrailingSlash: bases.UseTrailingSlash()}, bases
	}
	return layout.AddressPolicy(bases.UseTrailingSlash()), bases
}

func (a *ContentAPI) resolveRequestTarget(policy address.Policy, target string) string {
	decodedTarget, _, decErr := address.DecodePath(target)
	if resolved, ok := policy.ResolveRequest(target); ok && resolved.InsidePath != "" && (decErr != nil || resolved.InsidePath != decodedTarget) {
		return (&url.URL{Path: resolved.InsidePath}).EscapedPath()
	}
	return target
}

func (a *ContentAPI) publicEscapedPath(policy address.Policy, internalPath string) string {
	pub, ok := policy.PublicPath(internalPath)
	if !ok {
		pub = internalPath
	}
	return (&url.URL{Path: pub}).EscapedPath()
}

func (a *ContentAPI) publicURL(policy address.Policy, internalPath string) string {
	u, ok := seo.PublicURL(a.origin, policy, internalPath)
	if !ok {
		return ""
	}
	return u.String()
}

func (a *ContentAPI) absolute(path string) string {
	u, ok := seo.AbsoluteURL(a.origin, path)
	if !ok {
		return ""
	}
	return u.String()
}
func (a *ContentAPI) detailURL(path string) string {
	return a.representationURL(path, "")
}
func (a *ContentAPI) detailURLWithPolicy(policy address.Policy, path string) string {
	return a.representationURLWithPolicy(policy, path, "")
}
func (a *ContentAPI) representationURL(path, format string) string {
	return a.representationURLWithPolicy(address.Policy{}, path, format)
}
func (a *ContentAPI) absoluteInGarden(policy address.Policy, path string) string {
	return a.absolute(policyGardenPrefix(policy) + path)
}
func (a *ContentAPI) representationURLWithPolicy(policy address.Policy, path, format string) string {
	query := url.Values{"path": {a.publicEscapedPath(policy, path)}}
	if format != "" {
		query.Set("format", format)
	}
	return a.absoluteInGarden(policy, ContentAPIPath+"/content/resolve") + "?" + query.Encode()
}

func apiType(namespace, key, label string) contentAPIType {
	return contentAPIType{Namespace: namespace, Key: key, Label: label, Selector: url.PathEscape(namespace) + "/" + url.PathEscape(key)}
}
func (a *ContentAPI) summary(policy address.Policy, item storage.PublishedItem, kind contentAPIType) contentAPIItem {
	return contentAPIItem{ID: item.ContentID, Locale: item.Locale, Type: kind, Title: item.Title, Excerpt: item.Excerpt, CanonicalURL: a.publicURL(policy, item.Path), DetailURL: a.detailURLWithPolicy(policy, item.Path), MarkdownURL: a.representationURLWithPolicy(policy, item.Path, "markdown"), PublishedAt: item.PublishedAt.UTC(), UpdatedAt: item.UpdatedAt.UTC()}
}
func apiRuns(runs []content.Run) []contentAPIRun {
	result := make([]contentAPIRun, 0, len(runs))
	for _, r := range runs {
		result = append(result, contentAPIRun{Text: r.Text, Href: r.Href, Break: r.Break, Bold: r.Bold, Italic: r.Italic, Strike: r.Strike, Code: r.Code, Superscript: r.Superscript, Subscript: r.Subscript, Target: r.Target, Rel: r.Rel})
	}
	return result
}
func apiList(list *content.List) *contentAPIList {
	if list == nil {
		return nil
	}
	out := &contentAPIList{Ordered: list.Ordered, Start: list.Start, Reversed: list.Reversed, Type: list.Type, Items: make([]contentAPIListItem, 0, len(list.Items))}
	for _, item := range list.Items {
		out.Items = append(out.Items, contentAPIListItem{Runs: apiRuns(item.Runs), List: apiList(item.List)})
	}
	return out
}
func (a *ContentAPI) image(image content.BlockImage) *contentAPIImage {
	if !a.images || image.Width < 1 || image.Height < 1 {
		return nil
	}
	u := a.absolute(image.URL)
	if u == "" {
		return nil
	}
	variants := image.Variants()
	for index := range variants {
		variants[index].URL = a.absolute(variants[index].URL)
	}
	return &contentAPIImage{URL: u, Width: image.Width, Height: image.Height, Variants: variants, SrcSet: content.ImageSrcSet(variants)}
}
func (a *ContentAPI) video(video content.BlockVideo) *contentAPIVideo {
	u := a.absolute(video.URL)
	if !a.images || u == "" {
		return nil
	}
	out := &contentAPIVideo{URL: u, Width: video.Width, Height: video.Height, DurationMS: video.Duration.Milliseconds(), Subtitles: []contentAPISubtitles{}}
	if video.PosterURL != "" {
		out.PosterURL = a.absolute(video.PosterURL)
	}
	for _, track := range video.Subtitles {
		if u := a.absolute(track.URL); u != "" {
			out.Subtitles = append(out.Subtitles, contentAPISubtitles{Kind: track.Kind, URL: u, Locale: track.Locale, Label: track.Label})
		}
	}
	return out
}
func (a *ContentAPI) fields(fields content.ThemeFields) map[string]contentAPIField {
	out := make(map[string]contentAPIField, len(fields))
	for key, f := range fields {
		if f == nil || f.ThemeOnly {
			continue
		}
		field := contentAPIField{Kind: f.Kind, State: f.State}
		switch value := f.Value.(type) {
		case nil:
		case string:
			field.Value = value
			if f.RichText && f.Kind == "text" {
				field.Format = "html"
				field.Value = rendering.PublicFieldHTML(f)
			}
		case int64:
			field.Value = strconv.FormatInt(value, 10)
		case bool:
			field.Value = value
		case time.Time:
			field.Value = value.UTC().Format(time.RFC3339Nano)
		case content.ThemePrice:
			field.Value = contentAPIPrice{Amount: value.Amount, Currency: value.Currency}
		case []content.ThemeRow:
			rows := make([]contentAPIRow, 0, len(value))
			for _, row := range value {
				rows = append(rows, contentAPIRow{Layout: row.Layout, Fields: a.fields(row.Fields), Order: row.Order})
			}
			field.Value = rows
		case []content.ArticleLink:
			links := make([]contentAPILink, 0, len(value))
			for _, link := range value {
				path := link.URL
				if parsed, err := url.ParseRequestURI(link.URL); err == nil && !parsed.IsAbs() {
					path = parsed.Path
				}
				if u := a.absolute(path); u != "" {
					links = append(links, contentAPILink{Title: link.Title, URL: u, Locale: link.Locale})
				}
			}
			field.Value = links
		case content.BlockVideo:
			video := a.video(value)
			if video == nil {
				continue
			}
			field.Value = video
		case []content.BlockImage:
			if !a.images {
				continue
			}
			images := make([]contentAPIImage, 0, len(value))
			for _, image := range value {
				if projected := a.image(image); projected != nil {
					images = append(images, *projected)
				}
			}
			field.Value = images
		default:
			continue
		}
		out[key] = field
	}
	return out
}
func (a *ContentAPI) detail(page storage.PublicPage) contentAPIDetail {
	return a.detailBlocks(address.Policy{}, page, nil)
}

func (a *ContentAPI) detailWithPolicy(policy address.Policy, page storage.PublicPage) contentAPIDetail {
	return a.detailBlocks(policy, page, nil)
}

func (a *ContentAPI) detailBlocks(policy address.Policy, page storage.PublicPage, prepared []content.Block) contentAPIDetail {
	kind := apiType(page.TypeNamespace, page.TypeKey, page.TypeLabel)
	item := a.summary(policy, page.PublishedItem, kind)
	item.Documentation = apiDocumentation(page.Documentation)
	item.Excerpt = content.ReadExcerpt(page.Body)
	dto := contentAPIDetail{contentAPIItem: item, Fields: a.fields(page.Fields), Translations: make([]contentAPITranslation, 0, len(page.Alternates)), NoIndex: page.NoIndex || page.SEOSettings.ApplyTypeRobots(page.TypeKey, content.ReadSEO(page.Body)).NoIndex, PostsPage: page.IsPostsPage,
		Body: contentAPIBody{Format: "pressprout.public-blocks", Version: 1, Blocks: []contentAPIBlock{}}}
	if a.collectionTheme != nil || page.IsPostsPage {
		dto.CollectionsURL = a.collectionsURLWithPolicy(policy, page.Path, "")
	}
	if a.images && page.FeaturedImageVersionID != nil {
		dto.FeaturedImage = a.image(content.BlockImage{URL: content.FeaturedImagePath(page.ContentID, *page.FeaturedImageVersionID, page.FeaturedImageMediaType), Width: page.FeaturedImageWidth, Height: page.FeaturedImageHeight})
	}
	for _, translation := range page.Alternates {
		if u := a.publicURL(policy, translation.Path); u != "" {
			dto.Translations = append(dto.Translations, contentAPITranslation{Locale: translation.Locale, URL: u})
		}
	}
	rows := page.Fields.RootFlexibleRows()
	blocks := prepared
	if blocks == nil {
		blocks = content.PublicBlocksWithModules(page.Body, func(content.ModuleBlock) bool { dto.Body.Incomplete = true; return false })
	} else {
		content.PublicBlocksWithModules(page.Body, func(block content.ModuleBlock) bool {
			if page.PublicAggregates == nil || !page.PublicAggregates.Recognizes(block) {
				dto.Body.Incomplete = true
			}
			return false
		})
	}
	for _, b := range blocks {
		block := contentAPIBlock{Type: b.Type, Text: b.Text, Level: b.Level, List: apiList(b.List), Alt: b.Alt, Caption: b.Caption, Decorative: b.Decorative}
		if b.PublicAggregate != nil {
			block.Type = "public-aggregate"
			block.Text = ""
			block.Aggregate = b.PublicAggregate
			dto.Body.Blocks = append(dto.Body.Blocks, block)
			continue
		}
		if b.Blockquote {
			block.Type = "blockquote"
		}
		for _, p := range b.Paragraphs {
			block.Paragraphs = append(block.Paragraphs, apiRuns(p.Runs))
		}
		switch b.Type {
		case "image":
			rendition, ok := page.InlineImages[b.ImageVersionID]
			if !ok {
				continue
			}
			block.Image = a.image(content.BlockImage{URL: content.InlineImagePath(page.ContentID, b.ImageVersionID, rendition.MediaType), Width: rendition.Width, Height: rendition.Height})
			if block.Image == nil {
				continue
			}
		case "field-row":
			if b.FieldRow == nil {
				continue
			}
			row := rows[*b.FieldRow]
			if row == nil || row.ThemeOnly {
				continue
			}
			block.Row = &contentAPIRow{Layout: row.Key, Fields: a.fields(row.Fields), Order: row.Order}
			block.Text = ""
		case "paragraph", "heading", "list", "rich-text":
		default:
			dto.Body.Incomplete = true
			continue
		}
		dto.Body.Blocks = append(dto.Body.Blocks, block)
	}
	return dto
}
