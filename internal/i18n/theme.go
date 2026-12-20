// Package i18n loads immutable theme message catalogs independently of article translations.
package i18n

import (
	"bytes"
	"encoding/json/jsontext"
	json "encoding/json/v2"
	"fmt"
	"io"
	"iter"
	"maps"
	"math"
	"regexp"
	"slices"
	"strings"
	"unicode"

	"golang.org/x/text/feature/plural"
	"golang.org/x/text/language"
	"golang.org/x/text/message"

	"github.com/RCooLeR/Pressprout/internal/themelimits"
)

const (
	MaxLocales = themelimits.Entries
	// Reserve space for keys, maps and compiled forms even for empty translations.
	messageOverhead = 256
	maxTextBytes    = 4096
	maxOutputBytes  = 32 << 10
	maxArguments    = 8
)

var messageKey = regexp.MustCompile(`^[a-z][a-z0-9_-]*(\.[a-z][a-z0-9_-]*)+$`)

var pluralForms = map[string]plural.Form{
	"zero": plural.Zero, "one": plural.One, "two": plural.Two,
	"few": plural.Few, "many": plural.Many, "other": plural.Other,
}

type argument struct {
	text  string
	index int
}

type phrase struct {
	cost   int
	forms  map[plural.Form][]argument
	count  int
	plural bool
}

// Catalogs are prepared during theme installation and copied by NewBundle.
type Catalogs map[language.Tag]map[string]phrase

func ParseLocale(raw string) (language.Tag, error) {
	if raw == "" || len(raw) > 35 || strings.ContainsAny(raw, "_ \t\r\n") {
		return language.Und, fmt.Errorf("invalid BCP 47 locale %q", raw)
	}
	tag, err := language.Parse(raw)
	if err != nil {
		return language.Und, fmt.Errorf("invalid BCP 47 locale %q", raw)
	}
	return tag, nil
}

// Overlay adds a single release's catalog. By logical key, a child replaces
// the whole message for the same locale and keeps the remaining parent messages.
func (c Catalogs) Overlay(filename string, raw []byte) error {
	if c == nil {
		return fmt.Errorf("catalogs must be initialized")
	}
	name, ok := strings.CutSuffix(filename, ".json")
	tag, err := ParseLocale(name)
	if !ok || err != nil || tag.String() != name {
		return fmt.Errorf("catalog filename %q must use a canonical BCP 47 tag and .json", filename)
	}
	if len(raw) > themelimits.FileBytes {
		return fmt.Errorf("catalog %q exceeds %d bytes", filename, themelimits.FileBytes)
	}
	if _, present := c[tag]; !present && len(c) >= MaxLocales {
		return fmt.Errorf("inherited catalogs exceed %d locales", MaxLocales)
	}
	// Charge the effective catalogs across all locales. An override releases its
	// previous cost, including when a child replaces a large inherited phrase.
	remaining := themelimits.PackageBytes
	for locale, catalog := range c {
		if locale == tag {
			continue
		}
		for _, message := range catalog {
			remaining -= message.cost
		}
	}
	input := jsontext.NewDecoder(bytes.NewReader(raw))
	if start, err := input.ReadToken(); err != nil || start.Kind() != '{' {
		return fmt.Errorf("catalog %q must be a JSON object", filename)
	}
	resolved := make(map[string]phrase)
	charge := func(key string, message phrase) error {
		if message.cost > remaining {
			return fmt.Errorf("catalog %q exceeds the shared %d-byte theme message budget", filename, themelimits.PackageBytes)
		}
		remaining -= message.cost
		resolved[key] = message
		return nil
	}
	for input.PeekKind() != '}' {
		name, err := input.ReadToken()
		if err != nil || name.Kind() != '"' {
			return fmt.Errorf("catalog %q requires distinct message keys", filename)
		}
		key := name.String()
		if len(key) > 128 || !messageKey.MatchString(key) {
			return fmt.Errorf("catalog %q has an invalid namespaced message key", filename)
		}
		value, err := input.ReadValue()
		if err != nil {
			return fmt.Errorf("catalog %q message %q: %w", filename, key, err)
		}
		message, err := parsePhrase(value)
		if err != nil {
			return fmt.Errorf("catalog %q message %q: %w", filename, key, err)
		}
		message.cost = messageOverhead + len(key) + len(value)
		if err := charge(key, message); err != nil {
			return err
		}
	}
	if _, err := input.ReadToken(); err != nil {
		return fmt.Errorf("catalog %q: %w", filename, err)
	}
	if _, err := input.ReadToken(); err != io.EOF {
		return fmt.Errorf("catalog %q must contain exactly one JSON object", filename)
	}
	for key, inherited := range c[tag] {
		if _, replaced := resolved[key]; !replaced {
			if err := charge(key, inherited); err != nil {
				return err
			}
		}
	}
	c[tag] = resolved
	return nil
}

func parsePhrase(raw jsontext.Value) (phrase, error) {
	var source map[string]string
	var text string
	if err := json.Unmarshal(raw, &text); raw.Kind() == '"' && err == nil {
		source = map[string]string{"other": text}
	} else if err := json.Unmarshal(raw, &source); err != nil || source == nil {
		return phrase{}, fmt.Errorf("expected a message string or a plural form object")
	}
	if _, exists := source["other"]; !exists {
		return phrase{}, fmt.Errorf("plural forms require other")
	}
	value := phrase{forms: make(map[plural.Form][]argument, len(source)), plural: raw.Kind() == '{'}
	if value.plural {
		value.count = 1 // The first argument always chooses the plural form.
	}
	for _, name := range slices.Sorted(maps.Keys(source)) {
		form, ok := pluralForms[name]
		if !ok {
			return phrase{}, fmt.Errorf("unknown cardinal plural form %q", name)
		}
		segments, count, err := parseText(source[name])
		if err != nil {
			return phrase{}, err
		}
		value.count = max(value.count, count)
		value.forms[form] = segments
	}
	return value, nil
}

func parseText(text string) ([]argument, int, error) {
	if len(text) > maxTextBytes || strings.IndexFunc(text, unicode.IsControl) >= 0 {
		return nil, 0, fmt.Errorf("message must be plain text up to %d UTF-8 bytes", maxTextBytes)
	}
	var segments []argument
	count := 0
	for index := strings.IndexAny(text, "{}"); index >= 0; index = strings.IndexAny(text, "{}") {
		if text[index] != '{' || len(text)-index < 3 || text[index+2] != '}' || text[index+1] < '0' || text[index+1] >= '0'+maxArguments {
			return nil, 0, fmt.Errorf("expected a positional placeholder from {0} to {7}")
		}
		number := int(text[index+1] - '0')
		count = max(count, number+1)
		segments = append(segments, argument{text[:index], number})
		text = text[index+3:]
	}
	return append(segments, argument{text, -1}), count, nil
}

// Bundle contains validated, read-only catalogs for concurrent template use.
type Bundle struct {
	defaultTag language.Tag
	catalogs   Catalogs
}

func NewBundle(defaultName string, catalogs Catalogs) (*Bundle, error) {
	if defaultName == "" {
		defaultName = "en"
	}
	tag, err := ParseLocale(defaultName)
	if err != nil || tag.String() != defaultName {
		return nil, fmt.Errorf("default_locale must be a canonical BCP 47 tag")
	}
	if len(catalogs) > MaxLocales {
		return nil, fmt.Errorf("theme exceeds %d locales", MaxLocales)
	}
	bundle := &Bundle{defaultTag: tag, catalogs: make(Catalogs, len(catalogs))}
	all := make(map[string]phrase)
	locales := slices.SortedFunc(maps.Keys(catalogs), func(a, b language.Tag) int { return strings.Compare(a.String(), b.String()) })
	for _, locale := range locales {
		catalog := catalogs[locale]
		bundle.catalogs[locale] = maps.Clone(catalog)
		for _, key := range slices.Sorted(maps.Keys(catalog)) {
			phrase := catalog[key]
			if prior, exists := all[key]; exists && (prior.count != phrase.count || prior.plural != phrase.plural) {
				return nil, fmt.Errorf("message %q must use the same argument count and plural shape across locales", key)
			}
			all[key] = phrase
		}
	}
	return bundle, nil
}

func (b *Bundle) DefaultLocale() string { return b.defaultTag.String() }

// CheckCall ensures every template call can resolve its fallback message.
func (b *Bundle) CheckCall(key string, arguments int) error {
	value, _, ok := b.find(b.defaultTag, key)
	if !ok {
		return fmt.Errorf("theme message %q has no default locale fallback", key)
	}
	if value.count != arguments {
		return fmt.Errorf("theme message %q needs %d arguments", key, value.count)
	}
	return nil
}

// lookupOrder is shared with the theme inspector. A message can fall back
// independently of other keys in the same rendered page.
func (b *Bundle) lookupOrder(tag language.Tag) iter.Seq[language.Tag] {
	return func(yield func(language.Tag) bool) {
		for _, start := range [...]language.Tag{tag, b.defaultTag} {
			for locale := start; locale != language.Und; locale = locale.Parent() {
				if !yield(locale) {
					return
				}
			}
		}
		yield(language.Und)
	}
}

// CatalogLocales reports the available catalogs for a page locale, ordered by
// their first opportunity to supply a missing message. Only catalog names
// are exposed, so a trace cannot contain message text or interpolation values.
func (b *Bundle) CatalogLocales(locale string) []string {
	tag, err := ParseLocale(locale)
	if err != nil {
		tag = b.defaultTag
	}
	var names []string
	for candidate := range b.lookupOrder(tag) {
		if _, present := b.catalogs[candidate]; present && !slices.Contains(names, candidate.String()) {
			names = append(names, candidate.String())
		}
	}
	return names
}

func (b *Bundle) find(tag language.Tag, key string) (phrase, language.Tag, bool) {
	for locale := range b.lookupOrder(tag) {
		if replacement, ok := b.catalogs[locale][key]; ok {
			return replacement, locale, true
		}
	}
	return phrase{}, language.Und, false
}

// Translate returns plain text. html/template escapes its result in context.
func (b *Bundle) Translate(locale, key string, args ...any) (string, error) {
	tag, err := ParseLocale(locale)
	if err != nil {
		tag = b.defaultTag
	}
	value, resolved, ok := b.find(tag, key)
	if !ok || value.count != len(args) {
		return "", fmt.Errorf("missing or incompatible theme message %q", key)
	}
	form := plural.Other
	if value.plural {
		count, ok := signedInteger(args[0])
		if !ok || count < 0 || count > math.MaxInt {
			return "", fmt.Errorf("theme message %q requires a nonnegative integer as its first argument", key)
		}
		form = plural.Cardinal.MatchPlural(resolved, int(count), 0, 0, 0, 0)
	}
	segments := value.forms[form]
	if segments == nil {
		segments = value.forms[plural.Other]
	}
	formatted := make([]string, len(args))
	var printer *message.Printer
	for index, arg := range args {
		if number, ok := signedInteger(arg); ok {
			if printer == nil {
				printer = message.NewPrinter(resolved)
			}
			formatted[index] = printer.Sprintf("%d", number)
			continue
		}
		if text, ok := arg.(string); ok && len(text) <= maxTextBytes {
			formatted[index] = text
			continue
		}
		return "", fmt.Errorf("theme message %q requires integer or bounded text arguments", key)
	}
	var output strings.Builder
	for _, segment := range segments {
		output.WriteString(segment.text)
		if segment.index >= 0 {
			output.WriteString(formatted[segment.index])
		}
		if output.Len() > maxOutputBytes {
			return "", fmt.Errorf("theme message %q exceeds rendered size limit", key)
		}
	}
	return output.String(), nil
}

func signedInteger(value any) (int64, bool) {
	switch number := value.(type) {
	case int:
		return int64(number), true
	case int64:
		return number, true
	case int32:
		return int64(number), true
	default:
		return 0, false
	}
}
