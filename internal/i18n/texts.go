package i18n

import (
	"embed"
	"encoding/json/jsontext"
	json "encoding/json/v2"
	"fmt"
	"io/fs"
	"maps"
	"path"
	"slices"
	"strings"

	"golang.org/x/text/feature/plural"
	"golang.org/x/text/language"
)

// Texts are built-in texts written in English in code and translated by catalog files, one
// per BCP 47 tag (uk.json, pt-BR.json), grouped by namespace and keyed by the English text:
//
//	{"search": {"Search articles": "Пошук статей", "{count} results": {"one": "…", "few": "…", "other": "…"}}}
//
// Adding a language means adding its file. A text falls back from a regional catalog to its
// language and then to the English source, one text at a time. Placeholders are {name}.
type Texts struct {
	catalogs map[language.Tag]map[string]map[string]catalogText
}

type catalogText struct {
	value string
	forms map[plural.Form]string
}

//go:embed locales/*.json
var publicFiles embed.FS

// Public holds the texts the host writes into public pages, forms and download pages itself;
// themes translate their own templates from their catalogs.
var Public = MustLoadTexts(publicFiles, "locales")

// LoadTexts reads every <tag>.json catalog in dir.
func LoadTexts(fsys fs.FS, dir string) (*Texts, error) {
	entries, err := fs.ReadDir(fsys, dir)
	if err != nil {
		return nil, err
	}
	texts := &Texts{catalogs: map[language.Tag]map[string]map[string]catalogText{}}
	for _, entry := range entries {
		name, ok := strings.CutSuffix(entry.Name(), ".json")
		if !ok || entry.IsDir() {
			continue
		}
		tag, err := ParseLocale(name)
		if err != nil || tag.String() != name {
			return nil, fmt.Errorf("text catalog %q must be named by a canonical BCP 47 tag", entry.Name())
		}
		raw, err := fs.ReadFile(fsys, path.Join(dir, entry.Name()))
		if err != nil {
			return nil, err
		}
		var namespaces map[string]map[string]jsontext.Value
		if err := json.Unmarshal(raw, &namespaces); err != nil {
			return nil, fmt.Errorf("text catalog %q: %w", entry.Name(), err)
		}
		catalog := make(map[string]map[string]catalogText, len(namespaces))
		for namespace, messages := range namespaces {
			catalog[namespace] = make(map[string]catalogText, len(messages))
			for key, value := range messages {
				parsed, err := parseCatalogText(value)
				if err != nil {
					return nil, fmt.Errorf("text catalog %q %s %q: %w", entry.Name(), namespace, key, err)
				}
				catalog[namespace][key] = parsed
			}
		}
		texts.catalogs[tag] = catalog
	}
	return texts, nil
}

// MustLoadTexts loads embedded catalogs, which the build already checked.
func MustLoadTexts(fsys fs.FS, dir string) *Texts {
	texts, err := LoadTexts(fsys, dir)
	if err != nil {
		panic(err)
	}
	return texts
}

func parseCatalogText(raw jsontext.Value) (catalogText, error) {
	if raw.Kind() == '"' {
		var value string
		err := json.Unmarshal(raw, &value)
		return catalogText{value: value}, err
	}
	var forms map[string]string
	if err := json.Unmarshal(raw, &forms); err != nil || forms["other"] == "" {
		return catalogText{}, fmt.Errorf("expected text or plural forms with other")
	}
	parsed := catalogText{value: forms["other"], forms: make(map[plural.Form]string, len(forms))}
	for name, value := range forms {
		form, ok := pluralForms[name]
		if !ok {
			return catalogText{}, fmt.Errorf("unknown plural form %q", name)
		}
		parsed.forms[form] = value
	}
	return parsed, nil
}

// Locales lists English and every language with a catalog, sorted after English.
func (t *Texts) Locales() []string {
	names := make([]string, 0, len(t.catalogs)+1)
	for tag := range t.catalogs {
		if tag.String() != "en" {
			names = append(names, tag.String())
		}
	}
	slices.Sort(names)
	return append([]string{"en"}, names...)
}

func (t *Texts) find(locale, namespace, english string) (catalogText, language.Tag, bool) {
	tag, err := ParseLocale(locale)
	if err != nil {
		return catalogText{}, language.English, false
	}
	for candidate := tag; candidate != language.Und; candidate = candidate.Parent() {
		if value, ok := t.catalogs[candidate][namespace][english]; ok {
			return value, candidate, true
		}
	}
	return catalogText{}, language.English, false
}

// Get translates an English text for locale, or returns it unchanged.
func (t *Texts) Get(locale, namespace, english string) string {
	if value, _, ok := t.find(locale, namespace, english); ok {
		return value.value
	}
	return english
}

// Has reports whether locale's chain translates an English text.
func (t *Texts) Has(locale, namespace, english string) bool {
	_, _, ok := t.find(locale, namespace, english)
	return ok
}

// Format translates an English text and fills its {name} placeholders once.
func (t *Texts) Format(locale, namespace, english string, values map[string]string) string {
	return fill(t.Get(locale, namespace, english), values)
}

// Plural chooses the form for count: English one and other forms in code, a catalog's forms
// under the English other form. {count} receives the number.
func (t *Texts) Plural(locale, namespace, one, other string, count int, values map[string]string) string {
	forms := map[plural.Form]string{plural.One: one, plural.Other: other}
	resolved := language.English
	if value, tag, ok := t.find(locale, namespace, other); ok {
		forms, resolved = value.forms, tag
		if forms == nil {
			forms = map[plural.Form]string{plural.Other: value.value}
		}
	}
	chosen, ok := forms[plural.Cardinal.MatchPlural(resolved, count, 0, 0, 0, 0)]
	if !ok {
		chosen = forms[plural.Other]
	}
	filled := maps.Clone(values)
	if filled == nil {
		filled = map[string]string{}
	}
	filled["count"] = fmt.Sprint(count)
	return fill(chosen, filled)
}

func fill(template string, values map[string]string) string {
	if len(values) == 0 {
		return template
	}
	var out strings.Builder
	for {
		open := strings.IndexByte(template, '{')
		if open < 0 {
			break
		}
		closing := strings.IndexByte(template[open:], '}')
		if closing < 0 {
			break
		}
		name := template[open+1 : open+closing]
		value, ok := values[name]
		out.WriteString(template[:open])
		if ok {
			out.WriteString(value)
		} else {
			out.WriteString(template[open : open+closing+1])
		}
		template = template[open+closing+1:]
	}
	out.WriteString(template)
	return out.String()
}
