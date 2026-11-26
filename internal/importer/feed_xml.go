package importer

import (
	"bytes"
	"context"
	"encoding/xml"
	"errors"
	"io"
	"strings"
)

const (
	maxFeedSnapshotBytes = 16 << 20
	maxFeedEntries       = 10000
	maxFeedFieldBytes    = 8192
	maxFeedXMLDepth      = 64
)

var (
	errFeedXML      = errors.New("malformed XML")
	errFeedXMLLimit = errors.New("XML exceeds import limits")
)

type feedXML struct {
	ctx     context.Context
	source  *xml.Decoder
	decoder *xml.Decoder
	depth   int
	limit   int64
	bom     bool
}

func readFeedXML(ctx context.Context, file io.Reader, limit int64, root xml.Name, read func(*feedXML, xml.StartElement) error) error {
	source := xml.NewDecoder(io.LimitReader(file, limit+1))
	tokens := &feedXMLNamespaces{source: source, bindings: map[string]int{"xml": 1}}
	reader := &feedXML{ctx: ctx, source: source, decoder: xml.NewTokenDecoder(tokens), limit: limit}
	var found bool
	for {
		token, err := reader.next()
		if errors.Is(err, io.EOF) && found {
			return nil
		}
		if err != nil {
			if errors.Is(err, io.EOF) {
				return errFeedXML
			}
			return err
		}
		switch part := token.(type) {
		case xml.StartElement:
			if found || part.Name != root {
				return errFeedXML
			}
			found = true
			if err := read(reader, part); err != nil {
				return err
			}
		case xml.CharData:
			if !xmlWhitespace(part) {
				return errFeedXML
			}
		}
	}
}

func (r *feedXML) next() (xml.Token, error) {
	if err := r.ctx.Err(); err != nil {
		return nil, err
	}
	offset := r.source.InputOffset()
	token, err := r.decoder.Token()
	if r.source.InputOffset() > r.limit || errors.Is(err, errFeedXMLLimit) {
		return nil, errFeedXMLLimit
	}
	if err != nil {
		if errors.Is(err, io.EOF) && r.depth == 0 {
			return nil, io.EOF
		}
		// Decoder errors can quote file contents.
		return nil, errFeedXML
	}
	switch part := token.(type) {
	case xml.Directive:
		return nil, errFeedXML
	case xml.ProcInst:
		if strings.EqualFold(part.Target, "xml") && (part.Target != "xml" || offset != 0 && !(offset == 3 && r.bom)) {
			return nil, errFeedXML
		}
	case xml.StartElement:
		r.depth++
		seen := make(map[xml.Name]struct{}, len(part.Attr))
		for _, attr := range part.Attr {
			if _, duplicate := seen[attr.Name]; duplicate {
				return nil, errFeedXML
			}
			seen[attr.Name] = struct{}{}
		}
	case xml.EndElement:
		r.depth--
	case xml.CharData:
		if offset == 0 && bytes.HasPrefix(part, []byte("\uFEFF")) {
			r.bom = true
			return part[3:], nil
		}
	}
	return token, nil
}

// Validate namespace bindings before encoding/xml resolves prefixes. Its strict
// decoder otherwise accepts unknown prefixes and reports them as namespace URIs.
type feedXMLNamespaces struct {
	source   *xml.Decoder
	bindings map[string]int
	scopes   [][]string
}

func (n *feedXMLNamespaces) Token() (xml.Token, error) {
	token, err := n.source.RawToken()
	if err != nil {
		return nil, err
	}
	switch part := token.(type) {
	case xml.StartElement:
		if len(n.scopes) >= maxFeedXMLDepth || len(part.Attr) > 128 {
			return nil, errFeedXMLLimit
		}
		var scope []string
		for _, attr := range part.Attr {
			if attr.Name.Space == "xmlns" {
				if attr.Name.Local == "xmlns" || attr.Value == "" || !validXMLNamespaceBinding(attr.Name.Local, attr.Value) {
					return nil, errFeedXML
				}
				n.bindings[attr.Name.Local]++
				scope = append(scope, attr.Name.Local)
			} else if attr.Name == (xml.Name{Local: "xmlns"}) && !validXMLNamespaceBinding("", attr.Value) {
				return nil, errFeedXML
			}
		}
		if part.Name.Space == "xmlns" || !n.validName(part.Name) {
			return nil, errFeedXML
		}
		for _, attr := range part.Attr {
			if attr.Name.Space != "xmlns" && !n.validName(attr.Name) {
				return nil, errFeedXML
			}
		}
		n.scopes = append(n.scopes, scope)
	case xml.EndElement:
		if len(n.scopes) == 0 || !n.validName(part.Name) {
			return nil, errFeedXML
		}
		last := len(n.scopes) - 1
		for _, prefix := range n.scopes[last] {
			n.bindings[prefix]--
			if n.bindings[prefix] == 0 {
				delete(n.bindings, prefix)
			}
		}
		n.scopes = n.scopes[:last]
	}
	return token, nil
}

func (n *feedXMLNamespaces) validName(name xml.Name) bool {
	return !strings.ContainsRune(name.Local, ':') && (name.Space == "" || n.bindings[name.Space] > 0)
}

func validXMLNamespaceBinding(prefix, namespace string) bool {
	const xmlNamespace = "http://www.w3.org/XML/1998/namespace"
	const xmlnsNamespace = "http://www.w3.org/2000/xmlns/"
	return namespace != xmlnsNamespace && (prefix == "xml") == (namespace == xmlNamespace)
}

func (r *feedXML) children(visit func(xml.StartElement) error) error {
	for {
		token, err := r.next()
		if err != nil {
			return err
		}
		switch part := token.(type) {
		case xml.StartElement:
			if err := visit(part); err != nil {
				return err
			}
		case xml.CharData:
			if !xmlWhitespace(part) {
				return errFeedXML
			}
		case xml.EndElement:
			return nil
		}
	}
}

func (r *feedXML) value() (string, error) {
	var value strings.Builder
	for {
		token, err := r.next()
		if err != nil {
			return "", err
		}
		switch part := token.(type) {
		case xml.CharData:
			if value.Len()+len(part) > maxFeedFieldBytes {
				return "", errFeedXMLLimit
			}
			value.Write(part)
		case xml.StartElement:
			return "", errFeedXML
		case xml.EndElement:
			return value.String(), nil
		}
	}
}

func (r *feedXML) skip() error {
	depth := r.depth
	for r.depth >= depth {
		if _, err := r.next(); err != nil {
			return err
		}
	}
	return nil
}

func xmlWhitespace(data []byte) bool {
	for _, c := range data {
		if c != ' ' && c != '\n' && c != '\r' && c != '\t' {
			return false
		}
	}
	return true
}

func feedXMLAttribute(element xml.StartElement, name string) (string, bool) {
	for _, attr := range element.Attr {
		if attr.Name == (xml.Name{Local: name}) {
			return attr.Value, true
		}
	}
	return "", false
}

func readRSSChannel(r *feedXML, root xml.StartElement, visit func(xml.StartElement) error) error {
	if version, _ := feedXMLAttribute(root, "version"); version != "2.0" {
		return errors.New("expected an RSS 2.0 document")
	}
	var found bool
	err := r.children(func(element xml.StartElement) error {
		if found || element.Name != (xml.Name{Local: "channel"}) {
			return errFeedXML
		}
		found = true
		return r.children(visit)
	})
	if err == nil && !found {
		return errors.New("missing RSS channel")
	}
	return err
}

func readFeedField(r *feedXML, fields map[xml.Name]string, name xml.Name) error {
	if _, duplicate := fields[name]; duplicate {
		return errors.New("repeated XML field")
	}
	value, err := r.value()
	if err != nil {
		return err
	}
	fields[name] = value
	return nil
}
