package importer

import (
	"encoding/xml"
	"errors"
	"io"
	"strconv"
	"strings"
)

type wxrTermDefinition struct {
	ID                           int64
	Domain, Slug, Name, Parent   string
	Invalid, AmbiguousIdentity   bool
	AmbiguousID, AmbiguousDomain bool
}

func readWXRTermDefinition(decoder *xml.Decoder, start xml.StartElement) (wxrTermDefinition, error) {
	prefix := start.Name.Local + "_"
	slugName := prefix + "slug"
	displayName := prefix + "name"
	var term wxrTermDefinition
	switch start.Name.Local {
	case "category":
		term.Domain, slugName = "category", "category_nicename"
		displayName = "cat_name"
	case "tag":
		term.Domain = "post_tag"
	}
	var fields uint8
	for {
		token, err := decoder.Token()
		if err != nil {
			if errors.Is(err, io.EOF) {
				err = io.ErrUnexpectedEOF
			}
			return term, err
		}
		switch value := token.(type) {
		case xml.EndElement:
			return term, nil
		case xml.Directive:
			return term, errors.New("WXR directives and document types are unsupported")
		case xml.StartElement:
			var bit uint8
			var field *string
			switch value.Name.Local {
			case "term_id":
				bit = 1
			case "term_taxonomy":
				if start.Name.Local == "term" {
					bit, field = 2, &term.Domain
				}
			case slugName:
				bit, field = 4, &term.Slug
			case displayName:
				bit, field = 8, &term.Name
			case prefix + "parent":
				bit, field = 16, &term.Parent
			}
			if bit == 0 || value.Name.Space != wordpressNamespace {
				if err := decoder.Skip(); err != nil {
					return term, err
				}
				continue
			}
			content, nested, err := readWXRScalar(decoder)
			if err != nil {
				return term, err
			}
			if fields&bit != 0 || nested {
				term.Invalid = true
				if field == nil || field == &term.Domain || field == &term.Slug {
					term.AmbiguousIdentity = true
				}
				term.AmbiguousID = term.AmbiguousID || field == nil
				term.AmbiguousDomain = term.AmbiguousDomain || field == &term.Domain
				if fields&bit != 0 {
					continue
				}
			}
			fields |= bit
			if field == nil {
				id, err := strconv.ParseInt(content, 10, 64)
				term.Invalid = term.Invalid || err != nil || id < 1
				term.ID = id
			} else {
				*field = content
			}
		}
	}
}

func readWXRScalar(decoder *xml.Decoder) (string, bool, error) {
	var text strings.Builder
	nested := false
	for {
		token, err := decoder.Token()
		if err != nil {
			return "", false, err
		}
		switch value := token.(type) {
		case xml.EndElement:
			return text.String(), nested, nil
		case xml.CharData:
			text.Write(value)
		case xml.Directive:
			return "", false, errors.New("WXR directives and document types are unsupported")
		case xml.StartElement:
			nested = true
			if err := decoder.Skip(); err != nil {
				return "", false, err
			}
		}
	}
}
