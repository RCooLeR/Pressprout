package importer

import (
	"strings"

	"golang.org/x/net/html"
	"golang.org/x/net/html/atom"
)

// WordPress excerpts may contain HTML and character references. This copies
// visible text into the native excerpt while keeping the original source.
func wordpressExcerpt(source string) (string, error) {
	if !strings.ContainsAny(source, "<&") {
		return source, nil
	}
	nodes, err := html.ParseFragment(strings.NewReader(source), &html.Node{Type: html.ElementNode, Data: "div", DataAtom: atom.Div})
	if err != nil {
		return "", err
	}
	var text strings.Builder
	var boundary bool
	var visit func(*html.Node)
	visit = func(node *html.Node) {
		switch node.Type {
		case html.TextNode:
			if boundary && strings.TrimSpace(node.Data) == "" {
				return
			}
			if boundary && text.Len() > 0 {
				text.WriteByte('\n')
			}
			boundary = false
			text.WriteString(node.Data)
		case html.ElementNode:
			if node.Namespace != "" {
				return
			}
			switch node.DataAtom {
			case atom.Script, atom.Style, atom.Template, atom.Noscript, atom.Iframe, atom.Object:
				return
			}
			for _, attr := range node.Attr {
				if attr.Key == "hidden" {
					return
				}
			}
			switch node.DataAtom {
			case atom.Address, atom.Article, atom.Aside, atom.Blockquote, atom.Br, atom.Dd, atom.Div, atom.Dl, atom.Dt,
				atom.Figcaption, atom.Figure, atom.Footer, atom.H1, atom.H2, atom.H3, atom.H4, atom.H5, atom.H6,
				atom.Header, atom.Hr, atom.Li, atom.Main, atom.Nav, atom.Ol, atom.P, atom.Pre, atom.Section,
				atom.Table, atom.Td, atom.Th, atom.Tr, atom.Ul:
				boundary = true
				defer func() { boundary = true }()
			}
			for child := node.FirstChild; child != nil; child = child.NextSibling {
				visit(child)
			}
		}
	}
	for _, node := range nodes {
		visit(node)
	}
	return text.String(), nil
}
