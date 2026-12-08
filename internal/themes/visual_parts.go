package themes

import (
	"encoding/json/jsontext"
	json "encoding/json/v2"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/RCooLeR/Pressprout/internal/content"
	"github.com/RCooLeR/Pressprout/internal/i18n"
)

// VisualParts customizes the shared page header and footer. Empty settings
// keep the original visual release's templates and catalogs.
type VisualParts struct {
	HeaderCopy map[string]string `json:"header_copy,omitempty"`
	FooterCopy map[string]string `json:"footer_copy,omitempty"`
	Menu       *VisualMenu       `json:"menu,omitempty"`
}

// VisualMenu chooses one managed menu key across locales and where it appears.
type VisualMenu struct {
	Key       string `json:"key"`
	Placement string `json:"placement"`
}

func checkVisualPartsJSON(raw jsontext.Value) error {
	var fields map[string]jsontext.Value
	if err := json.Unmarshal(raw, &fields); err != nil || fields == nil {
		return fmt.Errorf("%w: parts must be an object", ErrInvalidVisualDesign)
	}
	for _, name := range []string{"header_copy", "footer_copy", "menu"} {
		if value, exists := fields[name]; exists {
			var entries map[string]jsontext.Value
			if err := json.Unmarshal(value, &entries); err != nil || entries == nil {
				return fmt.Errorf("%w: %s must be an object", ErrInvalidVisualDesign, name)
			}
			for _, entry := range entries {
				if entry.Kind() != '"' {
					return fmt.Errorf("%w: %s values must be strings", ErrInvalidVisualDesign, name)
				}
			}
		}
	}
	return nil
}

func (parts *VisualParts) normalized() (*VisualParts, error) {
	if parts == nil {
		return nil, nil
	}
	result := &VisualParts{}
	for _, field := range []struct {
		source map[string]string
		target *map[string]string
	}{{parts.HeaderCopy, &result.HeaderCopy}, {parts.FooterCopy, &result.FooterCopy}} {
		if len(field.source) > i18n.MaxLocales {
			return nil, fmt.Errorf("%w: localized part copy accepts at most %d languages", ErrInvalidVisualDesign, i18n.MaxLocales)
		}
		for locale, value := range field.source {
			tag, err := i18n.ParseLocale(locale)
			if err != nil || tag.String() != locale || !utf8.ValidString(value) || utf8.RuneCountInString(value) > 200 ||
				strings.ContainsFunc(value, func(r rune) bool { return unicode.IsControl(r) || r == '\u2028' || r == '\u2029' }) {
				return nil, fmt.Errorf("%w: localized part copy must be one line of at most 200 characters for each canonical BCP 47 language tag", ErrInvalidVisualDesign)
			}
			if value = strings.TrimSpace(value); value != "" {
				if *field.target == nil {
					*field.target = make(map[string]string)
				}
				(*field.target)[locale] = value
			}
		}
	}
	if parts.Menu != nil {
		menu := *parts.Menu
		if !content.ValidNavigationKey(menu.Key) || (menu.Placement != "header" && menu.Placement != "footer") {
			return nil, fmt.Errorf("%w: choose a valid managed menu and placement", ErrInvalidVisualDesign)
		}
		if menu.Key != "primary" || menu.Placement != "header" {
			result.Menu = &menu
		}
	}
	if result.HeaderCopy == nil && result.FooterCopy == nil && result.Menu == nil {
		return nil, nil
	}
	return result, nil
}

func (parts *VisualParts) equal(other *VisualParts) bool {
	if parts == nil || other == nil {
		return parts == other
	}
	if !maps.Equal(parts.HeaderCopy, other.HeaderCopy) || !maps.Equal(parts.FooterCopy, other.FooterCopy) {
		return false
	}
	if parts.Menu == nil || other.Menu == nil {
		return parts.Menu == other.Menu
	}
	return *parts.Menu == *other.Menu
}

func installVisualParts(files map[string][]byte, m *manifest, design VisualDesign, single, archive string) error {
	parts := visualPartsMarkup(design)
	for name, original := range map[string]string{"single.html": single, "archive.html": archive} {
		before, body, ok := strings.Cut(original, "<body>\n")
		if !ok {
			return fmt.Errorf("visual %s has no body", name)
		}
		_, main, ok := strings.Cut(body, "  <main>\n")
		if !ok {
			return fmt.Errorf("visual %s has no main section", name)
		}
		main, _, ok = strings.Cut(main, "  </main>\n")
		if !ok {
			return fmt.Errorf("visual %s has no main end", name)
		}
		navigation := visualNavigation
		if design.Parts.Menu != nil {
			m.Navigation[name] = design.Parts.Menu.Key
			if design.Parts.Menu.Placement == "footer" {
				navigation = strings.ReplaceAll(navigation, "navigation.primary", "navigation.footer")
			}
		}
		files["templates/"+name] = []byte(before + "<body>\n" + parts.headerCall + "  <main>\n" + main +
			"  </main>\n" + parts.footerCall + "</body>\n</html>\n" + navigation)
	}
	delete(files, "partials/visual-header.html")
	files["partials/visual-site-header.html"] = []byte(parts.header)
	files["partials/visual-site-footer.html"] = []byte(parts.footer)
	files["assets/reading.css"] = append(files["assets/reading.css"], []byte("\n.site-header > .site-navigation, .site-footer > .site-navigation { max-inline-size: none; margin-inline: 0; padding-inline: 0; }\n.site-footer p { margin: 0; }\n")...)
	// Each language the release has a catalog for, or copy in, names itself for the copy switch
	// (visual.copy-locale) and takes the parts' own texts from visual/parts/<tag>.json.
	partTexts := visualCatalogFiles("visual/parts")
	locales := map[string]bool{}
	for name := range files {
		if locale, ok := strings.CutPrefix(name, "locales/"); ok {
			locales[strings.TrimSuffix(locale, ".json")] = true
		}
	}
	for name := range partTexts {
		locales[strings.TrimSuffix(strings.TrimPrefix(name, "locales/"), ".json")] = true
	}
	for _, copy := range []map[string]string{design.Parts.HeaderCopy, design.Parts.FooterCopy} {
		for locale := range copy {
			locales[locale] = true
		}
	}
	for _, locale := range slices.Sorted(maps.Keys(locales)) {
		name := "locales/" + locale + ".json"
		phrases := map[string]jsontext.Value{}
		for _, raw := range [][]byte{files[name], partTexts[name]} {
			if raw == nil {
				continue
			}
			var added map[string]jsontext.Value
			if err := json.Unmarshal(raw, &added); err != nil {
				return err
			}
			maps.Copy(phrases, added)
		}
		phrases["visual.copy-locale"] = jsontext.Value(strconv.Quote(locale))
		catalog, err := json.Marshal(phrases, json.Deterministic(true))
		if err != nil {
			return err
		}
		files[name] = catalog
	}
	return nil
}

// Quote single-line user copy as a Go template string literal. The template
// engine still HTML-escapes the evaluated string as ordinary text. The English copy is the
// default; each other language with its own copy replaces it on that language's pages.
func visualCopyVariable(name string, copy map[string]string) string {
	variable := "{{" + name + " := " + strconv.Quote(copy["en"]) + "}}"
	for _, locale := range slices.Sorted(maps.Keys(copy)) {
		if locale != "en" {
			variable += "{{if eq (t .Locale \"visual.copy-locale\") " + strconv.Quote(locale) + "}}{{" + name + " = " + strconv.Quote(copy[locale]) + "}}{{end}}"
		}
	}
	return variable + "\n"
}

type compiledVisualParts struct {
	header, footer, headerCall, footerCall string
}

func visualPartsMarkup(design VisualDesign) compiledVisualParts {
	const navigationCall = "{{template \"visual-primary-navigation\" .}}\n"
	const showTitle = "(and .SiteTitle (ne .SiteTitle .Content.Title))"
	headerOrder := headerBlockOrder
	if design.Templates != nil && design.Templates.Header != nil {
		headerOrder = design.Templates.Header
	}
	identity := ""
	identityVisible := "false"
	if design.Header != "hidden" {
		identityVisible = showTitle
		identity = "{{if " + showTitle + "}}<p><strong>{{.SiteTitle}}</strong></p>{{end}}\n"
		if design.Header == "title-tagline" {
			identityVisible = "(or " + showTitle + " .Tagline)"
			identity += "{{with .Tagline}}<p>{{.}}</p>{{end}}\n"
		}
	}
	headerNavigation, footerNavigation := navigationCall, ""
	headerMenu, footerMenu := ".Navigation", "false"
	if design.Parts.Menu != nil && design.Parts.Menu.Placement == "footer" {
		headerNavigation, footerNavigation = "", navigationCall
		headerMenu, footerMenu = "false", ".Navigation"
	}
	// Shared partials cannot invoke the entry-local recursive menu template.
	// Keep the menu call and landmarks in the entry, and share the typed
	// identity, copy and feed content between both entry points.
	header := visualCopyVariable("$copy", design.Parts.HeaderCopy) + identity + "{{with $copy}}<p>{{.}}</p>{{end}}\n"
	headerCall := visualCopyVariable("$headerCopy", design.Parts.HeaderCopy) +
		"{{if or " + identityVisible + " " + headerMenu + " $headerCopy}}<header class=\"site-header\">\n"
	for _, block := range headerOrder {
		if block == "identity" {
			headerCall += "{{template \"partials/visual-site-header.html\" .}}\n"
		} else {
			headerCall += headerNavigation
		}
	}
	headerCall += "</header>{{end}}\n"
	footer := visualCopyVariable("$copy", design.Parts.FooterCopy) + "{{with $copy}}<p>{{.}}</p>{{end}}\n" + `{{with .Archive}}
  {{if .RSS}}<a href="{{.RSS}}">RSS</a>{{end}}
  {{if .Atom}}<a href="{{.Atom}}">Atom</a>{{end}}
  {{range .CommentFeeds}}<a href="{{.URL}}">{{.Label}}</a>{{end}}
{{end}}
`
	footerCall := visualCopyVariable("$footerCopy", design.Parts.FooterCopy) +
		"{{$feeds := false}}{{with .Archive}}{{$feeds = (or .RSS .Atom .CommentFeeds)}}{{end}}\n" +
		"{{if or $footerCopy " + footerMenu + " $feeds}}<footer class=\"site-footer\">\n" +
		footerNavigation + "{{template \"partials/visual-site-footer.html\" .}}\n</footer>{{end}}\n"
	return compiledVisualParts{header: header, footer: footer, headerCall: headerCall, footerCall: footerCall}
}
