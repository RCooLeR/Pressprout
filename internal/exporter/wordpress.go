// Package exporter writes a site's articles in formats other systems import.
package exporter

import (
	"bufio"
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/content"
	"github.com/RCooLeR/Pressprout/internal/rendering"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

// WordPressSource reads what a WXR export needs.
type WordPressSource interface {
	WordPressExportAuthors(context.Context, storage.WordPressExportQuery) ([]string, error)
	WordPressExport(context.Context, storage.WordPressExportQuery, func(storage.WordPressExportItem) error) error
	SiteGeneral(context.Context, uuid.UUID) (storage.SiteGeneralSettings, error)
}

// WordPressOptions names the site, its public origin (for links and media URLs) and the selection.
type WordPressOptions struct {
	Query  storage.WordPressExportQuery
	Origin url.URL
	// Title names the channel; the origin's host when empty.
	Title string
	// Now is the export time; time.Now when zero.
	Now time.Time
}

// ErrWordPressSelection reports an invalid type list or status.
var ErrWordPressSelection = errors.New("choose valid content type keys and a status of all, publish or draft")

// WordPress writes a WXR 1.2 document of the selected articles to w as it reads them. Bodies are
// HTML in the built-in theme's block markup. Featured and inline images become attachment
// items whose wp:attachment_url is the public rendition URL, so only approved images of
// published revisions are exported. Locales and translation groups travel as post meta.
func WordPress(ctx context.Context, source WordPressSource, w io.Writer, opts WordPressOptions) error {
	if !storage.ValidWordPressExportStatus(opts.Query.Status) || opts.Query.SiteID == uuid.Nil {
		return ErrWordPressSelection
	}
	settings, err := source.SiteGeneral(ctx, opts.Query.SiteID)
	if err != nil {
		return err
	}
	location := settings.Dates().Location()
	authors, err := source.WordPressExportAuthors(ctx, opts.Query)
	if errors.Is(err, storage.ErrInvalid) {
		return ErrWordPressSelection
	}
	if err != nil {
		return err
	}
	out := bufio.NewWriterSize(w, 64<<10)
	site := strings.TrimSuffix(opts.Origin.String(), "/")
	title := opts.Title
	if title == "" {
		title = opts.Origin.Host
	}
	now := opts.Now
	if now.IsZero() {
		now = time.Now()
	}
	fmt.Fprintf(out, `<?xml version="1.0" encoding="UTF-8"?>
<!-- WordPress eXtended RSS (WXR) 1.2 written by Pressprout on %s -->
<rss version="2.0" xmlns:excerpt="http://wordpress.org/export/1.2/excerpt/" xmlns:content="http://purl.org/rss/1.0/modules/content/" xmlns:wfw="http://wellformedweb.org/CommentAPI/" xmlns:dc="http://purl.org/dc/elements/1.1/" xmlns:wp="http://wordpress.org/export/1.2/">
<channel>
	<title>%s</title>
	<link>%s</link>
	<description></description>
	<pubDate>%s</pubDate>
	<wp:wxr_version>1.2</wp:wxr_version>
	<wp:base_site_url>%s</wp:base_site_url>
	<wp:base_blog_url>%s</wp:base_blog_url>
`, now.UTC().Format(time.RFC3339), text(title), text(site), now.UTC().Format(time.RFC1123Z), text(site), text(site))
	for i, author := range authors {
		fmt.Fprintf(out, "\t<wp:author><wp:author_id>%d</wp:author_id><wp:author_login>%s</wp:author_login><wp:author_display_name>%s</wp:author_display_name></wp:author>\n",
			i+1, cdata(author), cdata(author))
	}
	next := 0
	id := func() int { next++; return next }
	err = source.WordPressExport(ctx, opts.Query, func(item storage.WordPressExportItem) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		return writeItem(out, opts.Origin, location, item, id)
	})
	if errors.Is(err, storage.ErrInvalid) {
		return ErrWordPressSelection
	}
	if err != nil {
		return err
	}
	out.WriteString("</channel>\n</rss>\n")
	return out.Flush()
}

func writeItem(out *bufio.Writer, origin url.URL, location *time.Location, item storage.WordPressExportItem, id func() int) error {
	postID := id()
	var inline []uuid.UUID
	seen := make(map[uuid.UUID]bool)
	images := func(version uuid.UUID) (content.BlockImage, bool) {
		image, ok := item.InlineImages[version]
		if !ok {
			return content.BlockImage{}, false
		}
		if !seen[version] {
			inline = append(inline, version)
			seen[version] = true
		}
		return content.BlockImage{URL: absolute(origin, content.InlineImagePath(item.ContentID, version, image.MediaType)), Width: image.Width, Height: image.Height}, true
	}
	body, err := rendering.BodyHTML(item.Body, images)
	if err != nil {
		return fmt.Errorf("render article %s: %w", item.ContentID, err)
	}
	status, link, date, modified := "draft", absolute(origin, "/?p="+strconv.Itoa(postID)), item.CreatedAt, item.CreatedAt
	if item.Published {
		status, link, date, modified = "publish", absolute(origin, (&url.URL{Path: item.Path}).EscapedPath()), item.PublishedAt, item.ModifiedAt
		if item.Visibility == "private" {
			status = "private"
		}
	}
	// WordPress names post types by key alone; core posts and pages keep post and page.
	postType := item.TypeKey
	fmt.Fprintf(out, "\t<item>\n\t\t<title>%s</title>\n\t\t<link>%s</link>\n\t\t<pubDate>%s</pubDate>\n\t\t<dc:creator>%s</dc:creator>\n",
		text(item.Title), text(link), date.UTC().Format(time.RFC1123Z), cdata(item.Author))
	fmt.Fprintf(out, "\t\t<guid isPermaLink=\"false\">urn:uuid:%s</guid>\n\t\t<description></description>\n", item.ContentID)
	fmt.Fprintf(out, "\t\t<content:encoded>%s</content:encoded>\n\t\t<excerpt:encoded>%s</excerpt:encoded>\n", cdata(body), cdata(content.ReadExcerpt(item.Body)))
	fmt.Fprintf(out, "\t\t<wp:post_id>%d</wp:post_id>\n\t\t<wp:post_date>%s</wp:post_date>\n\t\t<wp:post_date_gmt>%s</wp:post_date_gmt>\n",
		postID, cdata(wpDate(date.In(location))), cdata(wpDate(date.UTC())))
	fmt.Fprintf(out, "\t\t<wp:post_modified>%s</wp:post_modified>\n\t\t<wp:post_modified_gmt>%s</wp:post_modified_gmt>\n",
		cdata(wpDate(modified.In(location))), cdata(wpDate(modified.UTC())))
	sticky := 0
	if item.Sticky {
		sticky = 1
	}
	fmt.Fprintf(out, "\t\t<wp:comment_status>closed</wp:comment_status>\n\t\t<wp:ping_status>closed</wp:ping_status>\n\t\t<wp:post_name>%s</wp:post_name>\n",
		cdata(lastSegment(item.Slug)))
	fmt.Fprintf(out, "\t\t<wp:status>%s</wp:status>\n\t\t<wp:post_parent>0</wp:post_parent>\n\t\t<wp:menu_order>0</wp:menu_order>\n\t\t<wp:post_type>%s</wp:post_type>\n\t\t<wp:post_password></wp:post_password>\n\t\t<wp:is_sticky>%d</wp:is_sticky>\n",
		cdata(status), cdata(postType), sticky)
	for _, term := range item.Terms {
		domain := "category"
		if term.Kind == "tag" {
			domain = "post_tag"
		}
		fmt.Fprintf(out, "\t\t<category domain=\"%s\" nicename=\"%s\">%s</category>\n", domain, text(term.Slug), cdata(term.Label))
	}
	meta := func(key, value string) {
		fmt.Fprintf(out, "\t\t<wp:postmeta><wp:meta_key>%s</wp:meta_key><wp:meta_value>%s</wp:meta_value></wp:postmeta>\n", cdata(key), cdata(value))
	}
	meta("_pressprout_content_id", item.ContentID.String())
	meta("_pressprout_locale", item.Locale)
	meta("_pressprout_translation_group", item.TranslationGroupID.String())
	var attachmentID int
	if item.FeaturedImage != nil {
		attachmentID = id()
		meta("_thumbnail_id", strconv.Itoa(attachmentID))
	}
	out.WriteString("\t</item>\n")
	writeAttachment := func(attachmentID int, version uuid.UUID, address string) {
		fmt.Fprintf(out, "\t<item>\n\t\t<title>%s</title>\n\t\t<link>%s</link>\n\t\t<guid isPermaLink=\"false\">urn:uuid:%s</guid>\n",
			text(item.Title), text(address), version)
		fmt.Fprintf(out, "\t\t<wp:post_id>%d</wp:post_id>\n\t\t<wp:post_date_gmt>%s</wp:post_date_gmt>\n\t\t<wp:post_name>%s</wp:post_name>\n",
			attachmentID, cdata(wpDate(date.UTC())), cdata(version.String()))
		fmt.Fprintf(out, "\t\t<wp:status>inherit</wp:status>\n\t\t<wp:post_parent>%d</wp:post_parent>\n\t\t<wp:post_type>attachment</wp:post_type>\n\t\t<wp:attachment_url>%s</wp:attachment_url>\n\t</item>\n",
			postID, cdata(address))
	}
	if image := item.FeaturedImage; image != nil {
		writeAttachment(attachmentID, image.VersionID, absolute(origin, content.FeaturedImagePath(item.ContentID, image.VersionID, image.MediaType)))
	}
	for _, version := range inline {
		writeAttachment(id(), version, absolute(origin, content.InlineImagePath(item.ContentID, version, item.InlineImages[version].MediaType)))
	}
	return out.Flush()
}

func wpDate(t time.Time) string { return t.Format("2006-01-02 15:04:05") }

func absolute(origin url.URL, path string) string {
	return strings.TrimSuffix(origin.String(), "/") + path
}

// lastSegment turns a hierarchical slug into WordPress's one-segment post_name.
func lastSegment(slug string) string {
	slug = strings.Trim(slug, "/")
	if i := strings.LastIndexByte(slug, '/'); i >= 0 {
		return slug[i+1:]
	}
	return slug
}

// stripIllegalXML removes code points forbidden by XML 1.0 (control characters
// other than tab, LF and CR, plus noncharacters U+FFFE and U+FFFF).
func stripIllegalXML(value string) string {
	return strings.Map(func(r rune) rune {
		if r == 0x09 || r == 0x0A || r == 0x0D ||
			(r >= 0x20 && r <= 0xD7FF) ||
			(r >= 0xE000 && r <= 0xFFFD) ||
			(r >= 0x10000 && r <= 0x10FFFF) {
			return r
		}
		return -1
	}, value)
}

// text escapes character data and attribute values.
func text(value string) string {
	var b strings.Builder
	_ = xml.EscapeText(&b, []byte(stripIllegalXML(value)))
	return b.String()
}

// cdata wraps value in CDATA sections, splitting any "]]>" it contains.
func cdata(value string) string {
	return "<![CDATA[" + strings.ReplaceAll(stripIllegalXML(value), "]]>", "]]]]><![CDATA[>") + "]]>"
}

// WordPressPreview reports losses using the same revision and public rendition
// selection as the download. Counts describe the selection at preview time.
type WordPressPreview struct {
	Articles      int `json:"articles"`
	Flattened     int `json:"flattened"`
	FieldRows     int `json:"field_rows"`
	MissingImages int `json:"missing_images"`
}

func PreviewWordPress(ctx context.Context, source WordPressSource, q storage.WordPressExportQuery) (WordPressPreview, error) {
	var preview WordPressPreview
	err := source.WordPressExport(ctx, q, func(item storage.WordPressExportItem) error {
		preview.Articles++
		if item.HasPagePosition {
			preview.Flattened++
		}
		for _, block := range content.PublicBlocks(item.Body) {
			switch block.Type {
			case "field-row":
				preview.FieldRows++
			case "image":
				if _, ok := item.InlineImages[block.ImageVersionID]; !ok {
					preview.MissingImages++
				}
			}
		}
		return nil
	})
	return preview, err
}
