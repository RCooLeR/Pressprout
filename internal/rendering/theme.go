package rendering

import (
	"errors"
	"fmt"
	"html/template"
	"io"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/RCooLeR/Pressprout/internal/builtinmodules"
	article "github.com/RCooLeR/Pressprout/internal/content"
	"github.com/RCooLeR/Pressprout/internal/i18n"
	"github.com/RCooLeR/Pressprout/internal/seo"
	"github.com/RCooLeR/Pressprout/internal/themelimits"
)

const (
	maxTemplateBytes = 256 << 10
	maxThemeEntries  = themelimits.Entries
)

var typeKeyPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]{0,63}$`)
var templateOwnerPattern = regexp.MustCompile(`^[a-z][a-z0-9.-]{0,95}@[0-9]{1,9}\.[0-9]{1,9}\.[0-9]{1,9}$`)

// Load compiles the built-in template and the entry templates of a trusted
// operator-prepared theme. An empty themeDir selects the built-in template.
func Load(themeDir string) (*Renderer, error) {
	if themeDir == "" {
		return LoadEntries(nil, nil)
	}
	root, err := os.OpenRoot(themeDir)
	if err != nil {
		return nil, fmt.Errorf("open theme: %w", err)
	}
	defer root.Close()
	options, err := readLocalThemeOptions(root)
	if err != nil {
		return nil, fmt.Errorf("load theme: %w", err)
	}
	entries, err := readTemplateDir(root, "templates", maxThemeEntries, IsEntryName)
	if err != nil {
		return nil, fmt.Errorf("load theme: %w", err)
	}
	partials, err := readTemplateDir(root, "partials", maxThemePartials, IsPartialName)
	if err != nil {
		return nil, fmt.Errorf("load theme: %w", err)
	}
	locales, err := readTemplateDir(root, "locales", i18n.MaxLocales, func(string) bool { return true })
	if err != nil {
		return nil, fmt.Errorf("load theme: %w", err)
	}
	catalogs := make(i18n.Catalogs, len(locales))
	for _, name := range slices.Sorted(maps.Keys(locales)) {
		if err := catalogs.Overlay(name, []byte(locales[name])); err != nil {
			return nil, err
		}
	}
	return LoadLocalizedTheme(entries, partials, nil, "", catalogs, options)
}

// LoadEntries compiles independent page entries from a prepared theme snapshot.
func LoadEntries(entries, assets map[string]string) (*Renderer, error) {
	return LoadComposition(entries, nil, assets)
}

// LoadComposition compiles each page entry with the shared partials it calls.
// Maps use filenames for sources and logical asset names for URLs.
func LoadComposition(entries, partialSources, assets map[string]string) (*Renderer, error) {
	return LoadLocalizedComposition(entries, partialSources, assets, "", nil)
}

// LoadLocalizedComposition prepares message helpers before parsing any templates.
func LoadLocalizedComposition(entries, partialSources, assets map[string]string, defaultLocale string, catalogs i18n.Catalogs) (*Renderer, error) {
	return LoadLocalizedCompositionWithOwners(entries, partialSources, assets, defaultLocale, catalogs, nil)
}

// LoadLocalizedCompositionWithOwners also records the installed id@version
// responsible for each entry. Entries without a release use a relative path.
func LoadLocalizedCompositionWithOwners(entries, partialSources, assets map[string]string, defaultLocale string, catalogs i18n.Catalogs, owners map[string]string) (*Renderer, error) {
	return LoadLocalizedCompositionWithLayouts(entries, partialSources, assets, defaultLocale, catalogs, owners, nil)
}

// LoadLocalizedCompositionWithLayouts compiles a composed release and exposes
// only the layouts explicitly declared by that release and its ancestors.
func LoadLocalizedCompositionWithLayouts(entries, partialSources, assets map[string]string, defaultLocale string, catalogs i18n.Catalogs, owners, layouts map[string]string) (*Renderer, error) {
	return LoadLocalizedTheme(entries, partialSources, assets, defaultLocale, catalogs, ThemeOptions{Owners: owners, Layouts: layouts})
}

// ThemeOptions contains the presentation metadata from a composed release.
type ThemeOptions struct {
	Collections                 map[string]CollectionQuery
	Owners, Layouts, Navigation map[string]string
	PartialOwners               map[string]string
	Packages                    []string
	ArchivePages                map[string]ArchivePageBinding
	// SectionLayouts are the layout families site sections can choose.
	SectionLayouts map[string]SectionLayout
	// Design is the theme's design scale, Palette its colours and Gradients
	// its gradients with their token labels and values; nil for a theme without
	// a scale. LayoutPreviews are the images of its flexible layouts for the
	// desk's module picker.
	Design         *DesignScale
	Palette        []PaletteColor
	Gradients      []GradientChoice
	LayoutPreviews map[string]LayoutPreview
}

// LoadLocalizedTheme compiles an immutable theme with its presentation metadata.
func LoadLocalizedTheme(entries, partialSources, assets map[string]string, defaultLocale string, catalogs i18n.Catalogs, options ThemeOptions) (*Renderer, error) {
	owners, layouts := options.Owners, options.Layouts
	collections, err := prepareCollections(entries, options.Collections)
	if err != nil {
		return nil, err
	}
	if err := validateNavigation(entries, options.Navigation); err != nil {
		return nil, err
	}
	if len(layouts) > maxThemeEntries {
		return nil, fmt.Errorf("theme exceeds %d declared layouts", maxThemeEntries)
	}
	if len(options.SectionLayouts) > maxThemeEntries {
		return nil, fmt.Errorf("theme exceeds %d section layouts", maxThemeEntries)
	}
	for key, layout := range options.SectionLayouts {
		if !validSectionLayoutKey(key) || !validLayoutLabel(layout.Label) || layout.TokenSet != "" && !validSectionLayoutKey(layout.TokenSet) {
			return nil, fmt.Errorf("invalid section layout %q", key)
		}
	}
	for _, owner := range options.Packages {
		if !templateOwnerPattern.MatchString(owner) {
			return nil, fmt.Errorf("invalid theme package identity")
		}
	}
	budget := maxComposedPartialBytes
	builtinBundle, err := builtinThemeBundle()
	if err != nil {
		return nil, err
	}
	builtinFuncs := themeFuncs(nil, builtinBundle)
	builtinFuncs["t"] = builtinBundle.Translate
	builtinFuncs["linkRuns"] = linkRuns
	builtinFuncs["spacedList"] = spacedList
	builtinFuncs["plainList"] = plainList
	var fallbackUsage templateUsage
	fallback, err := compile(defaultArticleEntryName, defaultHTML+defaultNavigationHTML+articleBlocksHTML, builtinFuncs, nil, &budget, builtinBundle, true, &fallbackUsage)
	if err != nil {
		return nil, err
	}
	archiveFallback, err := compile(defaultArchiveEntryName, defaultArchiveHTML+defaultNavigationHTML, builtinFuncs, nil, &budget, builtinBundle, true, nil)
	if err != nil {
		return nil, err
	}
	searchFallback, err := compile(defaultSearchEntryName, defaultSearchHTML+defaultNavigationHTML, builtinFuncs, nil, &budget, builtinBundle, true, nil)
	if err != nil {
		return nil, err
	}
	discussionFallback, err := compile(defaultDiscussionEntryName, defaultDiscussionHTML+defaultNavigationHTML, builtinFuncs, nil, &budget, builtinBundle, true, nil)
	if err != nil {
		return nil, err
	}
	notFoundFallback, err := compile(notFoundBuiltinName, defaultNotFoundHTML, themeFuncs(nil, builtinBundle), nil, &budget, nil, false, nil)
	if err != nil {
		return nil, err
	}
	funcs := themeFuncs(maps.Clone(assets), builtinBundle)
	bundle, err := i18n.NewBundle(defaultLocale, catalogs)
	if err != nil {
		return nil, err
	}
	funcs["t"] = bundle.Translate
	partials, err := parsePartials(partialSources, funcs)
	if err != nil {
		return nil, err
	}
	for _, name := range slices.Sorted(maps.Keys(partials)) {
		if err := checkTranslationCalls(partials[name].tree.Root, bundle); err != nil {
			return nil, fmt.Errorf("validate partial %q: %w", name, err)
		}
	}
	flexibleEntries, flexibleFallback, err := compileFlexibleEntries(partials, funcs, &budget)
	if err != nil {
		return nil, err
	}
	// The helpers read immutable release data and the locale already in the
	// public render gate. They contribute no untracked cache dependency.
	r := &Renderer{
		assets:         maps.Clone(assets),
		collections:    collections,
		sectionLayouts: options.SectionLayouts, tokenSets: tokenStylesheets(assets), design: newDesignRules(options.Design, options.Palette, options.Gradients, options.LayoutPreviews),
		fallback: fallback, archiveFallback: archiveFallback, searchFallback: searchFallback, discussionFallback: discussionFallback, notFoundFallback: notFoundFallback, cacheable: true,
		builtinBundle:     builtinBundle,
		themeBundle:       bundle,
		entries:           make(map[string]*template.Template, len(entries)),
		breadcrumbEntries: map[string]bool{fallback.Name(): fallbackUsage.breadcrumbs},
		queryEntries:      map[string]bool{fallback.Name(): fallbackUsage.queries},
		layoutEntries:     make(map[string]*template.Template, len(layouts)),
		flexibleEntries:   flexibleEntries,
		flexibleFallback:  flexibleFallback,
		layouts:           make([]Layout, 0, len(layouts)),
		archivePages:      maps.Clone(options.ArchivePages),
		navigation:        maps.Clone(options.Navigation),
		packages:          slices.Clone(options.Packages),
		dependencies: map[string][]string{
			fallback.Name():           {"builtin/article-blocks.html", "builtin/default-navigation.html"},
			archiveFallback.Name():    {"builtin/default-navigation.html"},
			searchFallback.Name():     {"builtin/default-navigation.html"},
			discussionFallback.Name(): {"builtin/default-navigation.html"},
		},
		sources: map[string]string{
			fallback.Name():           "builtin/" + fallback.Name(),
			archiveFallback.Name():    "builtin/" + archiveFallback.Name(),
			searchFallback.Name():     "builtin/" + searchFallback.Name(),
			discussionFallback.Name(): "builtin/" + discussionFallback.Name(),
			notFoundFallback.Name():   "builtin/" + notFoundFallback.Name(),
		},
	}
	for _, name := range slices.Sorted(maps.Keys(entries)) {
		source := entries[name]
		if !IsEntryName(name) || len(source) > maxTemplateBytes {
			return nil, fmt.Errorf("invalid theme entry %q", name)
		}
		label := "templates/" + name
		if owner := owners[name]; owner != "" {
			if !templateOwnerPattern.MatchString(owner) {
				return nil, fmt.Errorf("invalid release owner for theme entry %q", name)
			}
			label = owner + "/" + label
		}
		navigation := r.NavigationMenu(name) != ""
		var usage templateUsage
		t, err := compile(name, source, funcs, partials, &budget, bundle, navigation, &usage)
		if err != nil {
			return nil, err
		}
		dependencies := usage.dependencies
		for i, relativePath := range dependencies {
			if owner := options.PartialOwners[strings.TrimPrefix(relativePath, partPrefix)]; owner != "" {
				if !templateOwnerPattern.MatchString(owner) {
					return nil, fmt.Errorf("invalid release owner for theme partial %q", relativePath)
				}
				dependencies[i] = owner + "/" + relativePath
			}
		}
		slices.Sort(dependencies)
		r.entries[name] = t
		r.breadcrumbEntries[name] = usage.breadcrumbs
		r.queryEntries[name] = usage.queries
		r.sources[name] = label
		if len(dependencies) > 0 {
			r.dependencies[name] = dependencies
		}
		// Keep a legacy index available to articles even when its assumptions
		// make it unsuitable for an archive or missing page.
		if name == "index.html" {
			if smokeArchive(t, bundle.DefaultLocale(), navigation) == nil {
				r.archiveFallback = t
			}
			if entries[notFoundEntryName] == "" && smokeNotFound(t, bundle.DefaultLocale()) == nil {
				r.notFoundFallback = t
			}
		}
	}
	for _, key := range slices.Sorted(maps.Keys(layouts)) {
		name := layoutFilename(key)
		if name == "" || !validLayoutLabel(layouts[key]) {
			return nil, fmt.Errorf("invalid layout declaration %q", key)
		}
		if r.entries[name] == nil {
			return nil, fmt.Errorf("declared layout %q has no template", key)
		}
		r.layouts = append(r.layouts, Layout{Key: key, Label: layouts[key]})
		r.layoutEntries[key] = r.entries[name]
	}
	for key, binding := range r.archivePages {
		if r.layoutEntries[key] == nil || !validArchivePageBinding(binding) {
			return nil, fmt.Errorf("invalid archive page binding for layout %q", key)
		}
	}
	return r, nil
}

func readTemplateDir(root *os.Root, name string, limit int, supported func(string) bool) (map[string]string, error) {
	templates, err := root.OpenRoot(name)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer templates.Close()

	dir, err := templates.Open(".")
	if err != nil {
		return nil, err
	}
	defer dir.Close()
	entries, err := dir.ReadDir(limit + 1)
	if err != nil && !errors.Is(err, io.EOF) {
		return nil, err
	}
	if len(entries) > limit {
		return nil, fmt.Errorf("%s directory exceeds %d entries", name, limit)
	}
	sources := make(map[string]string)
	remaining := themelimits.PackageBytes
	for _, entry := range entries {
		base := entry.Name()
		if !supported(base) {
			continue
		}
		size := maxTemplateBytes
		if name == "locales" {
			size = min(themelimits.FileBytes, remaining)
		}
		source, err := readEntryLimit(templates, base, size)
		if err != nil {
			return nil, fmt.Errorf("read %s: %w", filepath.Join(name, base), err)
		}
		sources[base] = source
		if name == "locales" {
			remaining -= len(source)
		}
	}
	return sources, nil
}

func typeTemplateName(key string) string {
	if !typeKeyPattern.MatchString(key) {
		return ""
	}
	return "single-" + key + ".html"
}

// IsEntryName reports whether name is a supported public page template.
func IsEntryName(name string) bool {
	if name == archiveEntryName || name == searchEntryName || name == discussionEntryName || name == notFoundEntryName {
		return true
	}
	_, _, taxonomy := archiveTaxonomy(name)
	return taxonomy || archiveTypeKey(name) != "" || isArticleEntryName(name)
}

func isArticleEntryName(name string) bool {
	if name == "single.html" || name == "index.html" || articleOverrideName(name) || isSectionEntryName(name) {
		return true
	}
	if !strings.HasPrefix(name, "single-") || !strings.HasSuffix(name, ".html") {
		return false
	}
	key := strings.TrimSuffix(strings.TrimPrefix(name, "single-"), ".html")
	return typeTemplateName(key) == name
}

func readEntry(root *os.Root, name string) (string, error) {
	return readEntryLimit(root, name, maxTemplateBytes)
}

func readEntryLimit(root *os.Root, name string, limit int) (string, error) {
	info, err := root.Stat(name)
	if err != nil {
		return "", err
	}
	if !info.Mode().IsRegular() || info.Size() > int64(limit) {
		return "", fmt.Errorf("%s must be a regular file no larger than %d bytes", name, limit)
	}
	file, err := root.Open(name)
	if err != nil {
		return "", err
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, int64(limit)+1))
	if err != nil {
		return "", err
	}
	if len(data) > limit {
		return "", fmt.Errorf("%s exceeds %d bytes", name, limit)
	}
	return string(data), nil
}

func themeFuncs(assets map[string]string, builtinBundle *i18n.Bundle) template.FuncMap {
	return template.FuncMap{
		"rtl":              i18n.RTL,
		"renderBlocks":     renderBlocks,
		"renderNavigation": renderNavigation,
		"renderField":      renderField,
		"flexibleRow":      flexibleRow,
		breadcrumbHelper: func(trail []seo.Breadcrumb, locale string) (template.HTML, error) {
			return renderBreadcrumbs(builtinBundle, trail, locale)
		},
		"asset": func(name string) (string, error) {
			if url, ok := assets[name]; ok {
				return url, nil
			}
			return "", fmt.Errorf("undeclared theme asset %q", name)
		},
	}
}

func compile(name, source string, funcs template.FuncMap, partials sharedPartials, budget *int, bundle *i18n.Bundle, navigation bool, usage *templateUsage) (*template.Template, error) {
	t, err := template.New(name).Funcs(funcs).Option("missingkey=error").Parse(source)
	if err != nil {
		return nil, err
	}
	if err := partials.compose(t, budget); err != nil {
		return nil, err
	}
	if usage != nil {
		*usage = partials.reachable(t)
	}
	sample := presentation{
		Modules:         builtinmodules.Set{}.Flags(),
		Locale:          "en",
		NavigationLabel: "Primary navigation",
		CanonicalURL:    "https://example.com/en/sample",
		Dates:           article.SiteDates{},
		Content: content{
			TranslationsLabel: "Choose a language",
			Translations: []ArticleTranslation{
				{Locale: "en", Label: "English", URL: "https://example.com/en/sample", TargetLocale: "en", Current: true},
				{Locale: "uk", Label: "Українська", URL: "https://example.com/uk/sample", TargetLocale: "uk"},
				{Locale: "pl", Label: "Polski", Note: "Translation unavailable"},
			},
			Title:       "Sample title",
			PublishedAt: time.Date(2026, time.January, 1, 12, 0, 0, 0, time.UTC),
			TypeKey:     "sample",
			Revision:    1,
			Blocks: []block{
				{Type: "paragraph", Text: "Paragraph"},
				{Type: "heading", Text: "Heading", Level: 2},
				{Type: "rich-text", Paragraphs: []article.Paragraph{{Runs: []article.Run{{Text: "Text"}}}}},
				{Type: "image", Alt: "Sample image", Caption: "Sample caption", Image: &article.BlockImage{URL: "/sample.jpg", Width: 640, Height: 480}},
			},
		},
	}
	if bundle != nil {
		sample.Locale = bundle.DefaultLocale()
		for _, entry := range t.Templates() {
			if err := checkTranslationCalls(entry.Tree.Root, bundle); err != nil {
				return nil, fmt.Errorf("validate template %q: %w", entry.Name(), err)
			}
		}
	}
	if name == notFoundEntryName || name == notFoundBuiltinName {
		if err := smokeNotFound(t, sample.Locale); err != nil {
			return nil, fmt.Errorf("validate missing-page template %q: %w", name, err)
		}
		return t, nil
	}
	if name == searchEntryName || name == defaultSearchEntryName {
		if err := smokeSearch(t, sample.Locale, navigation); err != nil {
			return nil, err
		}
		return t, nil
	}
	if name == discussionEntryName || name == defaultDiscussionEntryName {
		if err := smokeDiscussion(t, sample.Locale, navigation); err != nil {
			return nil, fmt.Errorf("validate discussion template %q: %w", name, err)
		}
		return t, nil
	}
	_, _, taxonomy := archiveTaxonomy(name)
	if taxonomy || archiveTypeKey(name) != "" || name == archiveEntryName || name == defaultArchiveEntryName {
		if err := smokeArchive(t, sample.Locale, navigation); err != nil {
			return nil, err
		}
		return t, nil
	}
	if err := execute(io.Discard, t, sample); err != nil {
		return nil, fmt.Errorf("validate article template %q: %w", name, err)
	}
	cover := sample
	cover.Content.FeaturedImageURL = "/sample-cover.jpg"
	cover.Content.FeaturedImageAlt = "Sample cover"
	cover.Content.FeaturedImageCaption = "Sample caption"
	cover.Content.FeaturedImageWidth, cover.Content.FeaturedImageHeight = 1280, 720
	if err := execute(io.Discard, t, cover); err != nil {
		return nil, fmt.Errorf("validate article cover in %q: %w", name, err)
	}
	if usage != nil && usage.breadcrumbs {
		sample.Breadcrumbs = []seo.Breadcrumb{{Name: "Archive", URL: "/en"}, {Name: "Sample title"}}
		if err := execute(io.Discard, t, sample); err != nil {
			return nil, fmt.Errorf("validate article breadcrumbs in %q: %w", name, err)
		}
		sample.Breadcrumbs = nil
	}
	if navigation {
		sample.Navigation = navigationSample()
		if err := execute(io.Discard, t, sample); err != nil {
			return nil, fmt.Errorf("validate article navigation in %q: %w", name, err)
		}
	}
	return t, nil
}
