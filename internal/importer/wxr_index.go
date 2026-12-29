package importer

import (
	"crypto/sha256"
	"encoding/json"
	"encoding/xml"
	"errors"
	"io"
	"slices"
	"strconv"
	"strings"
)

const maxWXRNamespaceScope = 16 << 10

type wxrItemRange struct {
	offset, size int64
	digest       [sha256.Size]byte
}

// wxrItemIndex records byte spans from the original stream. Channel bindings
// share one cached wrapper or are selected as needed for an unusually big scope.
type wxrItemIndex struct {
	order            []int64
	attachmentOrder  []int64
	items            map[int64]wxrItemRange
	scope            string
	namespaces       map[string]string
	attachmentsOnly  bool
	splitAttachments bool
	maxBytes         int64
}

func collectWXRNamespaces(scope map[string]string, attrs []xml.Attr) {
	for _, attr := range attrs {
		switch {
		case attr.Name.Space == "xmlns":
			scope[attr.Name.Local] = attr.Value
		case attr.Name.Space == "" && attr.Name.Local == "xmlns":
			scope[""] = attr.Value
		}
	}
}

func (i *wxrItemIndex) setScope(namespaces map[string]string) {
	if len(namespaces) > 64 {
		i.namespaces = namespaces
		return
	}
	i.scope = wxrNamespaceScope(namespaces, maxWXRNamespaceScope)
	if i.scope == "" {
		i.namespaces = namespaces
	}
}

func wxrNamespaceScope(namespaces map[string]string, limit int) string {
	var keys []string
	for name := range namespaces {
		keys = append(keys, name)
	}
	slices.Sort(keys)
	var scope strings.Builder
	scope.WriteString("<scope")
	for _, name := range keys {
		uri := namespaces[name]
		if limit > 0 && scope.Len()+len(name)+len(uri) > limit {
			return ""
		}
		scope.WriteString(" xmlns")
		if name != "" {
			scope.WriteByte(':')
			scope.WriteString(name)
		}
		scope.WriteString(`="`)
		// xml.EscapeText cannot fail when writing to strings.Builder.
		_ = xml.EscapeText(&scope, []byte(uri))
		scope.WriteByte('"')
	}
	scope.WriteByte('>')
	if limit > 0 && scope.Len() > limit {
		return ""
	}
	return scope.String()
}

func (i *wxrItemIndex) record(id int64, item sourceItem, start, end int64) error {
	attachment := item.Type == "attachment"
	if i.attachmentsOnly && !attachment {
		return nil
	}
	// Bound the indexed span against the original export limit.
	limit := i.maxBytes
	if limit <= 0 {
		limit = maxWXRBytes
	}
	if start < 0 || end <= start || end > limit {
		return errors.New("WXR item byte range exceeds import limits")
	}
	digest, err := wxrItemDigest(item)
	if err != nil {
		return err
	}
	i.items[id] = wxrItemRange{offset: start, size: end - start, digest: digest}
	if i.splitAttachments && attachment {
		i.attachmentOrder = append(i.attachmentOrder, id)
	} else {
		i.order = append(i.order, id)
	}
	return nil
}

func usedWXRNamespaces(input io.Reader, inherited map[string]string) (map[string]string, error) {
	source := xml.NewDecoder(input)
	needed, declared := make(map[string]string), make(map[string]int)
	var stack [][]string
	use := func(prefix string) {
		if uri, ok := inherited[prefix]; ok && declared[prefix] == 0 {
			needed[prefix] = uri
		}
	}
	for {
		token, err := source.RawToken()
		if errors.Is(err, io.EOF) && len(stack) == 0 {
			return needed, nil
		}
		if err != nil {
			return nil, errors.New("could not read indexed WXR fragment namespaces")
		}
		switch elem := token.(type) {
		case xml.StartElement:
			var locals []string
			for _, attr := range elem.Attr {
				switch {
				case attr.Name.Space == "xmlns":
					locals = append(locals, attr.Name.Local)
				case attr.Name.Space == "" && attr.Name.Local == "xmlns":
					locals = append(locals, "")
				}
			}
			for _, prefix := range locals {
				declared[prefix]++
			}
			stack = append(stack, locals)
			use(elem.Name.Space) // An unprefixed element can use the default namespace.
			for _, attr := range elem.Attr {
				if attr.Name.Space != "" && attr.Name.Space != "xmlns" {
					use(attr.Name.Space)
				}
			}
		case xml.EndElement:
			if len(stack) == 0 {
				return nil, errors.New("unexpected end of indexed WXR fragment")
			}
			for _, prefix := range stack[len(stack)-1] {
				declared[prefix]--
			}
			stack = stack[:len(stack)-1]
		}
	}
}

func wxrItemDigest(item sourceItem) ([sha256.Size]byte, error) {
	// Include values omitted from diagnostic JSON when checking that a
	// reread still describes the same record. Never retain the encoded bytes.
	var untrustedTerms []int
	for i, term := range item.Terms {
		if term.Untrusted {
			untrustedTerms = append(untrustedTerms, i)
		}
	}
	var malformedTemplate bool
	for _, meta := range item.Meta {
		malformedTemplate = malformedTemplate || meta.malformedTemplate
	}
	data, err := json.Marshal(struct {
		sourceItem
		Password          string
		MenuOrder         string
		Comments          int
		UntrustedTerms    []int `json:",omitempty"`
		AmbiguousAuthor   bool  `json:",omitempty"`
		AmbiguousDate     bool  `json:",omitempty"`
		MalformedTemplate bool  `json:",omitempty"`
		InvalidSticky     bool  `json:",omitempty"`
	}{item, item.Password, item.MenuOrder, item.Comments.total, untrustedTerms, item.authorAmbiguous, item.publicationDateAmbiguous, malformedTemplate, item.stickyInvalid})
	return sha256.Sum256(data), err
}

func (i *wxrItemIndex) read(input io.ReadSeeker, id int64) (sourceItem, error) {
	span, ok := i.items[id]
	if !ok {
		return sourceItem{}, errors.New("WXR item is absent from the index")
	}
	if _, err := input.Seek(span.offset, io.SeekStart); err != nil {
		return sourceItem{}, err
	}
	scope := i.scope
	if scope == "" {
		// Inspect only the item's lexical names. Local declarations shadow
		// channel bindings from their opening tag to their closing tag.
		namespaces, err := usedWXRNamespaces(io.LimitReader(input, span.size), i.namespaces)
		if err != nil {
			return sourceItem{}, err
		}
		scope = wxrNamespaceScope(namespaces, 0)
		if _, err := input.Seek(span.offset, io.SeekStart); err != nil {
			return sourceItem{}, err
		}
	}
	// Bind the inherited prefixes before decoding the fragment. Reuse the
	// shared serialized scope and never read beyond this item's original span.
	source := xml.NewDecoder(io.MultiReader(strings.NewReader(scope), io.LimitReader(input, span.size), strings.NewReader("</scope>")))
	tokens := &wxrTokens{source: source}
	decoder := xml.NewTokenDecoder(tokens)
	if _, err := decoder.Token(); err != nil {
		return sourceItem{}, errors.New("could not restore WXR item namespace scope")
	}
	var item sourceItem
	// Include the item opening tag in the byte budget, without counting scope.
	tokens.item = &wxrItemQuota{start: source.InputOffset()}
	token, err := decoder.Token()
	root, ok := token.(xml.StartElement)
	if err != nil || !ok || root.Name.Space != "" || root.Name.Local != "item" ||
		decoder.DecodeElement(&item, &root) != nil || source.InputOffset() != int64(len(scope))+span.size {
		return sourceItem{}, errors.New("WXR item bytes changed after indexing")
	}
	item.Protected = item.Password != ""
	detected, err := strconv.ParseInt(strings.TrimSpace(item.ID), 10, 64)
	digest, digestErr := wxrItemDigest(item)
	if err != nil || detected != id || digestErr != nil || digest != span.digest {
		return sourceItem{}, errors.New("WXR item changed after indexing")
	}
	return item, nil
}
