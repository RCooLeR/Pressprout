// Package importer inventories and materializes offline WordPress exports.
package importer

import (
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"regexp"
	"strconv"
	"strings"
)

const (
	wordpressNamespace         = "http://wordpress.org/export/1.2/"
	maxWXRBytes                = 128 << 20
	maxConfigurableWXRBytes    = 1024 << 20
	maxItemBytes               = 2 << 20
	maxItems                   = 100000
	maxDuplicatePostIDExamples = 100
)

// Normalize the official WXR namespace aliases and enforce byte limits as
// tokens are read, including when the XML decoder skips a subtree.
type wxrTokens struct {
	source    *xml.Decoder
	strict    bool
	maxOffset int64
	depth     int
	item      *wxrItemQuota
}

func (r *wxrTokens) Token() (xml.Token, error) {
	start := r.source.InputOffset()
	token, err := r.source.Token()
	switch element := token.(type) {
	case xml.StartElement:
		element.Name.Space = canonicalWXRNamespace(element.Name.Space)
		token = element
	case xml.EndElement:
		element.Name.Space = canonicalWXRNamespace(element.Name.Space)
		token = element
	}
	end := r.source.InputOffset()
	if r.maxOffset != 0 && end > r.maxOffset {
		return nil, errWXRSizeLimit
	}
	if r.strict {
		switch token.(type) {
		case xml.Directive:
			return nil, errors.New("WXR directives and document types are unsupported")
		case xml.StartElement:
			r.depth++
			if r.depth > 64 {
				return nil, errors.New("WXR nesting exceeds import limits")
			}
		case xml.EndElement:
			r.depth--
		}
	}
	if r.item != nil && !r.item.accept(token, start, end) {
		return nil, errWXRSizeLimit
	}
	return token, err
}

var errWXRSizeLimit = errors.New("WXR exceeds import size limits")

// An item's direct WordPress comments each have their own byte budget. All
// remaining XML within the item is charged to the article's byte budget.
type wxrItemQuota struct {
	start, commentStart, commentBytes int64
	depth                             int
}

func (q *wxrItemQuota) accept(token xml.Token, start, end int64) bool {
	switch element := token.(type) {
	case xml.StartElement:
		if q.depth == 1 && (element.Name == xml.Name{Space: wordpressNamespace, Local: "comment"}) {
			q.commentStart = start
		}
		q.depth++
	case xml.EndElement:
		q.depth--
		if q.depth == 1 && q.commentStart != 0 {
			commentSize := end - q.commentStart
			if commentSize > maxItemBytes {
				return false
			}
			q.commentBytes += commentSize
			q.commentStart = 0
		}
	}
	if q.commentStart != 0 {
		return end-q.commentStart <= maxItemBytes
	}
	return end-q.start-q.commentBytes <= maxItemBytes
}

func canonicalWXRNamespace(space string) string {
	switch space {
	case "https://wordpress.org/export/1.2/":
		return wordpressNamespace
	case "https://wordpress.org/export/1.2/excerpt/":
		return wordpressNamespace + "excerpt/"
	default:
		return space
	}
}

var (
	shortcode = regexp.MustCompile(`\[([A-Za-z][A-Za-z0-9_-]{0,63})(?:[\s\]/])`)
)

// ErrDuplicatePostIDs identifies an export that needs source reconciliation
// before its records can be imported.
var ErrDuplicatePostIDs = errors.New("WXR contains duplicate source post IDs")

// DuplicatePostID gives one-based item positions in the original export so
// an operator can locate a collision even when both titles are identical.
type DuplicatePostID struct {
	PostID         int64 `json:"post_id"`
	FirstRecord    int   `json:"first_record"`
	RepeatedRecord int   `json:"repeated_record"`
}

type Inventory struct {
	Items                   int                            `json:"items"`
	Types                   map[string]int                 `json:"types"`
	Statuses                map[string]int                 `json:"statuses"`
	Locales                 map[string]int                 `json:"locales"`
	Blocks                  map[string]int                 `json:"blocks"`
	Shortcodes              map[string]int                 `json:"shortcodes"`
	MetaKeys                map[string]int                 `json:"meta_keys"`
	ACFFields               map[string]int                 `json:"acf_field_types"`
	ACFScreens              map[string]*ACFScreenInventory `json:"acf_screens,omitempty"`
	Unsupported             map[string]int                 `json:"unsupported"`
	DuplicatePostIDExamples []DuplicatePostID              `json:"duplicate_post_id_examples,omitempty"`
	Uploads                 *AttachmentReport              `json:"uploads,omitempty"`
	SEO                     *SEOInventory                  `json:"seo,omitempty"`
	Attribution             *WordPressAttributionInventory `json:"attribution,omitempty"`
	Discussion              *WordPressDiscussionInventory  `json:"discussion,omitempty"`
}

type sourceItem struct {
	ID          string           `xml:"http://wordpress.org/export/1.2/ post_id" json:"post_id"`
	Type        string           `xml:"http://wordpress.org/export/1.2/ post_type" json:"post_type"`
	Status      string           `xml:"http://wordpress.org/export/1.2/ status" json:"status"`
	Title       string           `xml:"title" json:"title"`
	Slug        string           `xml:"http://wordpress.org/export/1.2/ post_name" json:"slug"`
	Password    string           `xml:"http://wordpress.org/export/1.2/ post_password" json:"-"`
	Protected   bool             `xml:"-" json:"password_protected,omitempty"`
	Sticky      bool             `xml:"-" json:"is_sticky,omitempty"`
	Body        string           `xml:"http://purl.org/rss/1.0/modules/content/ encoded" json:"source_html"`
	Excerpt     string           `xml:"http://wordpress.org/export/1.2/excerpt/ encoded" json:"excerpt,omitempty"`
	Author      string           `xml:"http://purl.org/dc/elements/1.1/ creator" json:"author,omitempty"`
	PublishedAt string           `xml:"http://wordpress.org/export/1.2/ post_date_gmt" json:"source_date_gmt,omitempty"`
	ModifiedAt  string           `xml:"http://wordpress.org/export/1.2/ post_modified_gmt" json:"source_modified_gmt,omitempty"`
	Parent      string           `xml:"http://wordpress.org/export/1.2/ post_parent" json:"parent,omitempty"`
	MenuOrder   string           `xml:"http://wordpress.org/export/1.2/ menu_order" json:"-"`
	Link        string           `xml:"link" json:"source_url,omitempty"`
	Attachment  string           `xml:"http://wordpress.org/export/1.2/ attachment_url" json:"attachment_url,omitempty"`
	Meta        []metaEntry      `xml:"http://wordpress.org/export/1.2/ postmeta" json:"meta,omitempty"`
	Terms       []term           `xml:"category" json:"terms,omitempty"`
	Comments    wxrCommentCounts `xml:"http://wordpress.org/export/1.2/ comment" json:"-"`

	authorAmbiguous          bool
	publicationDateAmbiguous bool
	excerptAmbiguous         bool
	stickyInvalid            bool
	nativeExcerpt            string
	nativeSticky             bool
	discussionStatus         string
}

func (s *sourceItem) UnmarshalXML(decoder *xml.Decoder, start xml.StartElement) error {
	if s.Comments.detail != nil {
		return s.readDiscussionItem(decoder, start)
	}
	type itemXML sourceItem
	wire := struct {
		*itemXML
		Creator       wxrSingletonText `xml:"http://purl.org/dc/elements/1.1/ creator"`
		DateGMT       wxrSingletonText `xml:"http://wordpress.org/export/1.2/ post_date_gmt"`
		Excerpt       wxrSingletonText `xml:"http://wordpress.org/export/1.2/excerpt/ encoded"`
		Sticky        wxrSticky        `xml:"http://wordpress.org/export/1.2/ is_sticky"`
		CommentStatus discussionScalar `xml:"http://wordpress.org/export/1.2/ comment_status"`
	}{itemXML: (*itemXML)(s)}
	if err := decoder.DecodeElement(&wire, &start); err != nil {
		return err
	}
	s.Author, s.authorAmbiguous = wire.Creator.text, wire.Creator.ambiguous
	s.PublishedAt, s.publicationDateAmbiguous = wire.DateGMT.text, wire.DateGMT.ambiguous
	s.Excerpt, s.excerptAmbiguous = wire.Excerpt.text, wire.Excerpt.ambiguous
	if s.Type == "post" {
		s.Sticky, s.stickyInvalid = wire.Sticky.value, wire.Sticky.invalid
	}
	s.discussionStatus = wire.CommentStatus.status()
	return nil
}

type wxrSticky struct {
	value, seen, invalid bool
}

func (s *wxrSticky) UnmarshalXML(decoder *xml.Decoder, _ xml.StartElement) error {
	text, nested, err := readWXRScalar(decoder)
	if err != nil {
		return err
	}
	value := text == "1"
	s.invalid = s.invalid || nested || (text != "0" && !value) || (s.seen && s.value != value)
	s.seen, s.value = true, value
	return nil
}

type wxrSingletonText struct {
	text      string
	ambiguous bool
}

func (s *wxrSingletonText) UnmarshalXML(decoder *xml.Decoder, _ xml.StartElement) error {
	text, nested, err := readWXRScalar(decoder)
	if err != nil {
		return err
	}
	s.ambiguous = s.ambiguous || nested || (s.text != "" && text != "" && s.text != text)
	if text != "" {
		s.text = text
	}
	return nil
}

type metaEntry struct {
	Key   string `xml:"http://wordpress.org/export/1.2/ meta_key" json:"key"`
	Value string `xml:"http://wordpress.org/export/1.2/ meta_value" json:"value"`

	malformedTemplate bool
}

func (m *metaEntry) UnmarshalXML(decoder *xml.Decoder, _ xml.StartElement) error {
	var keys, values int
	var template, nested bool
	for {
		token, err := decoder.Token()
		if err != nil {
			return err
		}
		switch element := token.(type) {
		case xml.EndElement:
			m.malformedTemplate = template && (nested || keys != 1 || values != 1)
			return nil
		case xml.StartElement:
			key := element.Name.Local == "meta_key"
			if element.Name.Space != "http://wordpress.org/export/1.2/" || (!key && element.Name.Local != "meta_value") {
				if err := decoder.Skip(); err != nil {
					return err
				}
				continue
			}
			value, hasNested, err := readWXRScalar(decoder)
			if err != nil {
				return err
			}
			nested = nested || hasNested
			if key {
				keys++
				template = template || value == "_wp_page_template"
				m.Key = value
			} else {
				values++
				m.Value = value
			}
		}
	}
}

type term struct {
	Domain    string `xml:"domain,attr" json:"domain"`
	Key       string `xml:"nicename,attr" json:"key"`
	Name      string `xml:",chardata" json:"name"`
	Untrusted bool   `xml:"-" json:"-"`
}

func (t *term) UnmarshalXML(decoder *xml.Decoder, start xml.StartElement) error {
	type termXML term
	var value termXML
	if err := decoder.DecodeElement(&value, &start); err != nil {
		return err
	}
	*t = term(value)
	domains, keys := 0, 0
	t.Untrusted = start.Name.Space != ""
	for _, attr := range start.Attr {
		switch attr.Name.Local {
		case "domain":
			domains++
			t.Untrusted = t.Untrusted || attr.Name.Space != ""
		case "nicename":
			keys++
			t.Untrusted = t.Untrusted || attr.Name.Space != ""
		}
	}
	t.Untrusted = t.Untrusted || domains != 1 || keys != 1
	return nil
}

// Inspect reads WXR without modifying the target or following any URL. ACF may
// contain offline Local JSON field descriptions alongside WXR metadata.
func Inspect(wxr, acf io.Reader) (Inventory, error) {
	return InspectWithUploads(wxr, acf, nil)
}

func newInventory() Inventory {
	return Inventory{Types: map[string]int{}, Statuses: map[string]int{}, Locales: map[string]int{}, Blocks: map[string]int{},
		Shortcodes: map[string]int{}, MetaKeys: map[string]int{}, ACFFields: map[string]int{}, Unsupported: map[string]int{}}
}

func walkWXR(input io.Reader, info *Inventory, visit func(int64, sourceItem) error) error {
	return scanWXR(input, info, visit, nil)
}

// Only Inspect supplies duplicate diagnostics. Import and menu consumers
// always reject a repeated ID rather than visiting an ambiguous record.
func scanWXR(input io.Reader, info *Inventory, visit func(int64, sourceItem) error, duplicate func(DuplicatePostID)) error {
	return scanIndexedWXR(input, info, visit, duplicate, nil)
}

func scanIndexedWXR(input io.Reader, info *Inventory, visit func(int64, sourceItem) error, duplicate func(DuplicatePostID), index *wxrItemIndex) error {
	return scanWXRWithTerms(input, info, visit, duplicate, index, nil)
}

func scanWXRWithTerms(input io.Reader, info *Inventory, visit func(int64, sourceItem) error, duplicate func(DuplicatePostID), index *wxrItemIndex, visitTerm func(wxrTermDefinition) error) error {
	return scanWXRWithOptions(input, info, visit, duplicate, index, visitTerm, false)
}

func scanWXRWithOptions(input io.Reader, info *Inventory, visit func(int64, sourceItem) error, duplicate func(DuplicatePostID), index *wxrItemIndex, visitTerm func(wxrTermDefinition) error, discussion bool) error {
	return scanWXRWithLimit(input, info, visit, duplicate, index, visitTerm, discussion, maxWXRBytes)
}

func scanWXRWithLimit(input io.Reader, info *Inventory, visit func(int64, sourceItem) error, duplicate func(DuplicatePostID), index *wxrItemIndex, visitTerm func(wxrTermDefinition) error, discussion bool, limitBytes int64) error {
	if limitBytes <= 0 {
		limitBytes = maxWXRBytes
	}
	if limitBytes > maxConfigurableWXRBytes {
		limitBytes = maxConfigurableWXRBytes
	}
	reader := &io.LimitedReader{R: input, N: limitBytes + 1}
	source := xml.NewDecoder(reader)
	tokens := &wxrTokens{source: source, maxOffset: limitBytes, strict: discussion}
	decoder := xml.NewTokenDecoder(tokens)
	depth, items, channelDepth := 0, 0, 0
	terms := 0
	sawRSS, sawVersion, closed := false, false, false
	seen := map[int64]int{}
	locale := "unspecified"
	var namespaces map[string]string
	if index != nil {
		*index = wxrItemIndex{items: make(map[int64]wxrItemRange),
			attachmentsOnly: index.attachmentsOnly, splitAttachments: index.splitAttachments, maxBytes: limitBytes}
		namespaces = make(map[string]string)
	}
	for {
		tokenOffset := source.InputOffset()
		token, err := decoder.Token()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			if errors.Is(err, errWXRSizeLimit) {
				return fmt.Errorf("WXR exceeds %d bytes: %w", limitBytes, err)
			}
			return fmt.Errorf("read WXR at byte %d: %w", source.InputOffset(), err)
		}
		switch value := token.(type) {
		case xml.Directive:
			return errors.New("WXR directives and document types are unsupported")
		case xml.StartElement:
			depth++
			if depth > 64 || (depth == 1 && (value.Name.Local != "rss" || sawRSS)) {
				return errors.New("expected one WXR rss document with bounded nesting")
			}
			if depth == 1 {
				sawRSS = true
				if index != nil {
					collectWXRNamespaces(namespaces, value.Attr)
				}
			}
			if depth == 2 && value.Name.Local == "channel" {
				if channelDepth != 0 {
					return errors.New("WXR contains multiple channels")
				}
				channelDepth = depth
				if index != nil {
					collectWXRNamespaces(namespaces, value.Attr)
					index.setScope(namespaces)
				}
			}
			if channelDepth == 0 || depth != channelDepth+1 || closed {
				continue
			}
			switch {
			case value.Name.Space == wordpressNamespace && value.Name.Local == "wxr_version":
				var version string
				if err := decoder.DecodeElement(&version, &value); err != nil || strings.TrimSpace(version) != "1.2" || sawVersion {
					return errors.New("expected WordPress WXR version 1.2")
				}
				sawVersion = true
				depth--
			case value.Name.Space == "" && value.Name.Local == "language":
				var language string
				if err := decoder.DecodeElement(&language, &value); err != nil {
					return fmt.Errorf("read WXR channel language: %w", err)
				}
				if language != "" {
					locale = language
				}
				depth--
			case value.Name.Space == "" && value.Name.Local == "item":
				if !sawVersion || items >= maxItems {
					return errors.New("WXR item requires a preceding version and an export within item limits")
				}
				if source.InputOffset()-tokenOffset > maxItemBytes {
					return fmt.Errorf("WXR item %d exceeds import size limits: %w", items+1, errWXRSizeLimit)
				}
				quota := wxrItemQuota{start: tokenOffset, depth: 1}
				tokens.item = &quota
				var item sourceItem
				if discussion {
					item.Comments.detail = new(wxrDiscussionEntries)
				}
				if err := decoder.DecodeElement(&item, &value); err != nil {
					if errors.Is(err, errWXRSizeLimit) {
						if discussion {
							return &WordPressDiscussionError{Code: "size_limit", Item: items + 1}
						}
						return fmt.Errorf("WXR item %d exceeds import size limits: %w", items+1, err)
					}
					var issue *WordPressDiscussionError
					if errors.As(err, &issue) {
						issue.Item = items + 1
					}
					return fmt.Errorf("read WXR item %d: %w", items+1, err)
				}
				tokens.item = nil
				id, err := strconv.ParseInt(strings.TrimSpace(item.ID), 10, 64)
				if err != nil || id < 1 || (!discussion && (item.Type == "" || len(item.Type) > 128 || len(item.Status) > 64)) {
					return fmt.Errorf("WXR item %d has a missing or duplicate identity, invalid type or status", items+1)
				}
				if first, exists := seen[id]; exists {
					if discussion {
						return &WordPressDiscussionError{Code: "duplicate_post_id", Item: items + 1, FirstItem: first, PostID: id}
					}
					if duplicate == nil || index != nil {
						return fmt.Errorf("WXR item %d has a duplicate identity from item %d: %w", items+1, first, ErrDuplicatePostIDs)
					}
					duplicate(DuplicatePostID{PostID: id, FirstRecord: first, RepeatedRecord: items + 1})
				} else {
					seen[id] = items + 1
				}
				item.Protected = item.Password != ""
				if index != nil {
					if err := index.record(id, item, tokenOffset, source.InputOffset()); err != nil {
						return err
					}
				}
				items++
				depth--
				if info != nil {
					info.record(item, locale)
					if info.SEO != nil && articleType(item.Type) {
						focusLocale := locale
						if info.SEO.focusLocale != nil {
							focusLocale = info.SEO.focusLocale(id, item, locale)
						}
						info.recordSEO(id, convertWordPressSEO(info.SEO.Provider, focusLocale, item))
					}
				}
				if visit != nil {
					if err := visit(id, item); err != nil {
						return err
					}
				}
			case info != nil && value.Name.Space == wordpressNamespace && value.Name.Local == "author":
				info.Unsupported["author_accounts"]++
			case value.Name.Space == wordpressNamespace && (value.Name.Local == "category" || value.Name.Local == "tag" || value.Name.Local == "term"):
				if info != nil {
					info.Unsupported["taxonomy_definitions"]++
				}
				if visitTerm != nil {
					terms++
					if terms > maxItems {
						return errors.New("WXR taxonomy definitions exceed import limits")
					}
					definition, err := readWXRTermDefinition(decoder, value)
					if err != nil {
						return fmt.Errorf("read WXR taxonomy definition %d: %w", terms, err)
					}
					if source.InputOffset()-tokenOffset > maxItemBytes || source.InputOffset() > limitBytes {
						return fmt.Errorf("WXR taxonomy definition %d exceeds import size limits", terms)
					}
					if err := visitTerm(definition); err != nil {
						return err
					}
					depth--
				}
			}
		case xml.EndElement:
			if channelDepth != 0 && depth == channelDepth && value.Name.Local == "channel" {
				closed = true
			}
			depth--
		case xml.CharData:
			if depth == 0 && strings.TrimSpace(string(value)) != "" {
				return errors.New("unexpected text outside WXR document")
			}
		}
	}
	if !sawRSS || !sawVersion || !closed || depth != 0 || reader.N == 0 {
		return errors.New("incomplete or oversized WXR 1.2 export")
	}
	return nil
}

func (info *Inventory) recordDuplicatePostID(example DuplicatePostID) {
	info.Unsupported["duplicate_post_ids"]++
	if len(info.DuplicatePostIDExamples) < maxDuplicatePostIDExamples {
		info.DuplicatePostIDExamples = append(info.DuplicatePostIDExamples, example)
	}
}

func (info *Inventory) record(item sourceItem, locale string) {
	info.Items++
	if info.Discussion == nil {
		info.Discussion = new(WordPressDiscussionInventory)
	}
	info.Discussion.record(item.Comments, item.discussionStatus)
	info.Types[item.Type]++
	info.Statuses[item.Status]++
	info.Locales[locale]++
	if articleType(item.Type) && importableStatus(item.Status) {
		if info.Attribution == nil {
			info.Attribution = new(WordPressAttributionInventory)
		}
		info.Attribution.record(item)
	}
	for _, marker := range markBlocks(item.Body) {
		if marker.closing {
			continue
		}
		name := strings.TrimPrefix(marker.name, "core/")
		info.Blocks[name]++
		switch name {
		case "paragraph", "heading":
		case "image", "gallery", "file", "audio", "video", "media-text":
			info.Unsupported["media_block_references"]++
		default:
			info.Unsupported["extension_blocks"]++
		}
	}
	for _, match := range shortcode.FindAllStringSubmatch(item.Body, -1) {
		info.Shortcodes[match[1]]++
		info.Unsupported["shortcodes"]++
	}
	for _, meta := range item.Meta {
		info.MetaKeys[meta.Key]++
		if strings.HasPrefix(meta.Key, "_yoast_") || strings.HasPrefix(meta.Key, "_aioseo_") || strings.HasPrefix(meta.Key, "rank_math_") {
			info.Unsupported["seo_metadata"]++
		}
		if meta.Key == "_thumbnail_id" && meta.Value != "" && meta.Value != "0" {
			info.Unsupported["featured_attachment_references"]++
		}
	}
	for _, entry := range []struct {
		key string
		n   int
	}{{"comments", item.Comments.total}, {"taxonomy_assignments", len(item.Terms)}} {
		if entry.n != 0 {
			info.Unsupported[entry.key] += entry.n
		}
	}
	if item.Type == "attachment" || item.Attachment != "" {
		info.Unsupported["attachment_records_without_file_bytes"]++
	}
	if item.Protected {
		info.Unsupported["source_password_protection"]++
	}
	if item.Type != "attachment" && !articleType(item.Type) {
		info.Unsupported["non_article_records"]++
	}
}
