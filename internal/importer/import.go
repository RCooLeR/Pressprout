package importer

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	jsonv2 "encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"golang.org/x/text/language"
	"github.com/RCooLeR/Pressprout/internal/content"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

const maxReportDetails = 1000

var mappingKey = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{0,127}$`)

// MaxWordPressMappingBytes bounds the JSON input for one import, including
// all files that contribute type, item and localized term mappings.
const MaxWordPressMappingBytes = 16 << 20

type Mapping struct {
	SourceKey    string                 `json:"source_key"`
	Garden       string                 `json:"garden,omitempty"`
	SEOProvider  string                 `json:"seo_provider,omitempty"`
	ConvertLists bool                   `json:"convert_lists,omitempty"`
	Types        map[string]TypeMapping `json:"types"`
	// TemplateTypes selects an exact source template within a WordPress post
	// type. A type-wide entry in Types can cover the remaining templates.
	TemplateTypes map[string]map[string]TypeMapping       `json:"template_types,omitempty"`
	Items         map[string]ItemMapping                  `json:"items,omitempty"`
	Attachments   map[string]uuid.UUID                    `json:"attachments,omitempty"`
	PostObjects   map[string]map[string]PostObjectMapping `json:"post_objects,omitempty"`
	Taxonomies    map[string]TaxonomyMapping              `json:"taxonomies,omitempty"`
	Authors       WordPressAuthorMappings                 `json:"authors,omitzero"`
}

type TypeMapping struct {
	TypeID    uuid.UUID               `json:"type_id"`
	Locale    string                  `json:"locale"`
	Garden    string                  `json:"garden,omitempty"`
	Fields    map[string]FieldMapping `json:"fields,omitempty"`
	ACFScreen *ACFLocationContext     `json:"acf_screen,omitempty"`
}

type ItemMapping struct {
	Locale      string `json:"locale,omitempty"`
	Garden      string `json:"garden,omitempty"`
	Group       string `json:"translation_group,omitempty"`
	PublishPath string `json:"publish_path,omitempty"`
}

type Target interface {
	TypeSchemaStatus(context.Context, uuid.UUID, uuid.UUID) (storage.TypeSchemaStatus, error)
	ImportWordPressItem(context.Context, storage.WordPressImportInput) (storage.WordPressImportResult, error)
}

type Options struct {
	SiteID, ActorID, HostID, GardenID uuid.UUID
	// Gardens maps garden keys and canonical UUID strings to per-garden language
	// layouts and path suggesters for multi-garden WordPress imports.
	Gardens map[string]GardenTarget
	// Languages is the host's language layout, which approved and suggested routes must fit.
	// The zero layout prefixes every language.
	Languages      storage.LanguageLayout
	Publish        bool
	FeaturedImages bool
	InlineImages   bool
	ConvertLists   bool
	SEOProvider    string
	// ImportAttachment registers a private version from a validated upload-relative path.
	// Its boolean reports whether the version was newly registered.
	ImportAttachment func(context.Context, int64, string) (storage.PrivateFileVersion, bool, error)
	// Progress, when set, receives the number of source items Apply has just
	// finished materializing, so a caller can report a running count.
	Progress func(items int)
	// SuggestPath, when set, gives a published item the mapping names no publish_path for
	// the path its destination type's permalink template suggests, from the WordPress slug
	// and publication date. Without it such items stay drafts. A suggestion never moves an
	// article that is already published elsewhere: publishing there keeps a redirect.
	SuggestPath func(typeID uuid.UUID, locale, slug string, published time.Time) (string, error)
	// MaxWXRBytes overrides the default WXR byte ceiling when positive (capped at 1 GiB).
	MaxWXRBytes int64
}

func (run *wordpressRun) advance(items int) {
	if run.opts.Progress != nil {
		run.opts.Progress(items)
	}
}

type ItemResult struct {
	ExternalID int64                          `json:"external_id"`
	Result     *storage.WordPressImportResult `json:"result,omitempty"`
	Outcome    string                         `json:"outcome"`
	Reason     string                         `json:"reason,omitempty"`
}

type Report struct {
	Inventory               Inventory         `json:"inventory"`
	SourceKey               string            `json:"source_key"`
	FileSHA256              string            `json:"file_sha256,omitempty"`
	Outcomes                map[string]int    `json:"outcomes"`
	Published               int               `json:"published"`
	SEOFocusUpdated         int               `json:"seo_focus_updated,omitempty"`
	PublicationHeld         int               `json:"seo_publication_held,omitempty"`
	ListsPublicationHeld    int               `json:"lists_publication_held,omitempty"`
	ListsPublicationHeldIDs []int64           `json:"lists_publication_held_ids,omitempty"`
	Details                 []ItemResult      `json:"details"`
	OmittedDetails          int               `json:"omitted_details"`
	Complete                bool              `json:"complete"`
	Attachments             *AttachmentReport `json:"attachments,omitempty"`
	// SuggestedPaths counts items published at their type's permalink template (Options.SuggestPath).
	SuggestedPaths        int                         `json:"suggested_paths,omitempty"`
	MappedTermAssignments int                         `json:"mapped_term_assignments,omitempty"`
	Attribution           *WordPressAttributionReport `json:"attribution,omitempty"`

	lastOrdinaryDetail int
}

// ErrUnreconciled reports a completed run with items that need operator review.
var ErrUnreconciled = errors.New("import completed with conflicts or rejected items")

func ReadMapping(input io.Reader) (Mapping, error) {
	raw, err := io.ReadAll(io.LimitReader(input, MaxWordPressMappingBytes+1))
	if err != nil || len(raw) > MaxWordPressMappingBytes {
		return Mapping{}, errors.New("could not read mapping within size limit")
	}
	var mapping Mapping
	if err := jsonv2.Unmarshal(raw, &mapping, jsonv2.RejectUnknownMembers(true)); err != nil {
		return Mapping{}, fmt.Errorf("read WordPress mapping: %w", err)
	}
	if err := validateWordPressMapping(mapping); err != nil {
		return Mapping{}, err
	}
	return mapping, nil
}

func validateWordPressMapping(mapping Mapping) error {
	if !mappingKey.MatchString(mapping.SourceKey) || len(mapping.Types)+len(mapping.TemplateTypes) == 0 {
		return errors.New("mapping requires a source_key and at least one type mapping")
	}
	if !validMappingGardenRef(mapping.Garden) {
		return fmt.Errorf("invalid destination garden %q", mapping.Garden)
	}
	if err := validateSEOProvider(mapping.SEOProvider); err != nil {
		return err
	}
	if err := validateMappingRoutes(mapping); err != nil {
		return err
	}
	for rawID, entry := range mapping.Items {
		id, err := strconv.ParseInt(rawID, 10, 64)
		if err != nil || id < 1 || strconv.FormatInt(id, 10) != rawID ||
			(entry.Locale != "" && canonicalLocale(entry.Locale) == "") ||
			!validMappingGardenRef(entry.Garden) ||
			(entry.Group != "" && !mappingKey.MatchString(entry.Group)) {
			return fmt.Errorf("invalid item mapping for %q", rawID)
		}
	}
	for rawID, version := range mapping.Attachments {
		if !attachmentID(rawID) || version == uuid.Nil {
			return errors.New("attachment mappings require positive integer source IDs and nonzero media version UUIDs")
		}
	}
	if err := validatePostObjectEntries(mapping.PostObjects); err != nil {
		return err
	}
	if err := validateTaxonomyMappings(mapping.Taxonomies); err != nil {
		return err
	}
	if err := validateWordPressAuthors(mapping.Authors); err != nil {
		return err
	}
	return nil
}

// Apply preflights the WXR and mappings before materializing independent items
// or mutually dependent groups. Each group commits atomically. Checkpoints let
// a retry resume from the start of the file.
func Apply(ctx context.Context, target Target, input io.ReadSeeker, acf io.Reader, mapping Mapping, opts Options) (Report, error) {
	info := newInventory()
	report := Report{Inventory: info, SourceKey: mapping.SourceKey, Outcomes: map[string]int{}, Details: []ItemResult{}}
	if err := validateTaxonomyMappings(mapping.Taxonomies); err != nil {
		return report, err
	}
	if err := validateWordPressAuthors(mapping.Authors); err != nil {
		return report, err
	}
	if err := opts.applyMappingOptions(mapping); err != nil {
		return report, err
	}
	if err := report.Inventory.selectSEOProvider(opts.SEOProvider); err != nil {
		return report, err
	}
	if opts.SiteID == uuid.Nil || opts.ActorID == uuid.Nil || (opts.Publish && opts.HostID == uuid.Nil && opts.GardenID == uuid.Nil && len(opts.Gardens) == 0) {
		return report, errors.New("import requires site and actor IDs, plus host or garden ID when publishing")
	}
	if err := validateMappingRoutes(mapping); err != nil {
		return report, err
	}
	definitions, err := loadImportACF(acf, mapping, &report.Inventory)
	if err != nil {
		return report, err
	}
	plans, corePosts, err := validateTargets(ctx, target, mapping, definitions, opts.SiteID)
	if err != nil {
		return report, err
	}
	attachments, err := resolveAttachmentMappings(ctx, target, opts.SiteID, mapping.Attachments)
	if err != nil {
		return report, err
	}
	relations, err := newPostObjectImport(ctx, target, opts.SiteID, mapping, definitions, plans)
	if err != nil {
		return report, err
	}
	run := wordpressRun{target: target, mapping: mapping, definitions: definitions, plans: plans, corePosts: corePosts, opts: opts, report: &report,
		relations: relations, attachments: attachments, destinations: indexRouteDestinations(mapping), taxonomyLocales: indexTaxonomyLocales(mapping.Taxonomies)}
	if err := run.validateMappingGardens(); err != nil {
		return report, err
	}
	if opts.ImportAttachment != nil {
		if run.attachments == nil {
			run.attachments = make(map[string]verifiedAttachment)
		}
		report.Attachments = &AttachmentReport{Outcomes: map[string]int{}, Details: []AttachmentResult{}}
		defer report.Attachments.finalizeDetails()
		run.index = &wxrItemIndex{attachmentsOnly: true, splitAttachments: true}
	}
	if relations != nil && relations.index != nil {
		run.index = relations.index
		run.index.splitAttachments = opts.ImportAttachment != nil
	}
	if report.Inventory.SEO != nil {
		report.Inventory.SEO.focusLocale = func(id int64, item sourceItem, sourceLocale string) string {
			_, destination, inScreen, err := mapping.selectRoute(item)
			if err != nil || !inScreen {
				return sourceLocale
			}
			return destinationLocale(destination, mapping.Items[strconv.FormatInt(id, 10)])
		}
	}
	err = run.preflight(ctx, input)
	if report.Inventory.SEO != nil {
		report.Inventory.SEO.focusLocale = nil
	}
	if err != nil {
		return report, err
	}
	if opts.ImportAttachment != nil {
		if err := run.applyAttachments(ctx, input); err != nil {
			return report, err
		}
	}
	if relations != nil && relations.index != nil {
		err = run.applyInDependencyOrder(ctx, input)
	} else {
		if _, err := input.Seek(0, io.SeekStart); err != nil {
			return report, fmt.Errorf("reopen WXR for materialization: %w", err)
		}
		err = walkWXR(input, nil, func(id int64, item sourceItem) error {
			if err := run.applyOne(ctx, id, item); err != nil {
				return err
			}
			run.advance(1)
			return nil
		})
	}
	if err != nil {
		return report, err
	}
	report.Complete = true
	if report.Outcomes["conflict"] > 0 || report.Outcomes["rejected"] > 0 || report.PublicationHeld > 0 || report.ListsPublicationHeld > 0 ||
		(report.Attribution != nil && report.Attribution.HistoricalPublicationHeld > 0) ||
		(report.Attachments != nil && (report.Attachments.Outcomes["missing"] > 0 || report.Attachments.Outcomes["rejected"] > 0 || report.Attachments.Outcomes["conflict"] > 0)) {
		return report, ErrUnreconciled
	}
	return report, nil
}

func validateTargets(ctx context.Context, target Target, mapping Mapping, definitions map[mappingRoute]acfDefinitions, site uuid.UUID) (map[mappingRoute]*acfPlan, map[mappingRoute]bool, error) {
	plans := map[mappingRoute]*acfPlan{}
	corePosts := map[mappingRoute]bool{}
	for route, destination := range mapping.routes() {
		current, err := target.TypeSchemaStatus(ctx, site, destination.TypeID)
		if err != nil {
			return nil, nil, fmt.Errorf("resolve mapped type %q: %w", route.label(), err)
		}
		plan, err := prepareACFTarget(destination.Fields, definitions[route], current.Definition.Fields)
		if err != nil {
			return nil, nil, fmt.Errorf("validate mapped type %q: %w", route.label(), err)
		}
		plans[route] = plan
		corePosts[route] = current.Definition.Namespace == "core" && current.Definition.Key == "post"
	}
	return plans, corePosts, nil
}

// Use the same preflight for offline compilation and import into a registered
// type. A generated mapping must be usable before any WXR data is available.
func prepareACFTarget(mappings map[string]FieldMapping, definitions acfDefinitions, target []storage.FieldDefinition) (*acfPlan, error) {
	fields := make(map[uuid.UUID]storage.FieldDefinition, len(target))
	for _, field := range target {
		fields[field.ID] = field
	}
	// Older reference fields can still receive either kind of UUID. A typed
	// destination must agree with the source before any article is written.
	for key, mapped := range mappings {
		field := fields[mapped.FieldID]
		editor := field.ReferenceEditor
		source, err := definitions.unique(key)
		if err != nil {
			return nil, err
		}
		gallery := source.Type == "gallery"
		if field.ReferenceList != (gallery || (mapped.PostObject && acfReferenceList(source))) {
			return nil, errors.New("ACF reference mapping does not match destination list cardinality")
		}
		if (gallery && editor != "image") ||
			(editor != "" && ((mapped.PostObject && editor != "article") ||
				(!mapped.PostObject && acfAttachmentEditor(source.Type) != editor))) {
			return nil, errors.New("ACF reference mapping does not match the destination picker")
		}
	}
	if needsNestedACF(mappings, definitions) {
		return compileACFPlan(mappings, definitions, fields)
	}
	used := make(map[uuid.UUID]bool, len(mappings))
	for source, mapped := range mappings {
		field := fields[mapped.FieldID]
		definition, err := definitions.unique(source)
		if err != nil {
			return nil, err
		}
		if !strings.HasPrefix(source, "field_") || !mappingKey.MatchString(source) || used[mapped.FieldID] ||
			field.ID == uuid.Nil || field.ParentID != uuid.Nil || field.Kind != mapped.Kind || definition.nested ||
			mapped.Layout != "" || len(mapped.Layouts) != 0 || !supportsFlatACFMapping(definition, mapped) {
			return nil, errors.New("ACF key must map to a distinct supported top-level field of matching kind")
		}
		used[mapped.FieldID] = true
	}
	return nil, nil
}

func supportsFlatACFMapping(source acfField, mapped FieldMapping) bool {
	if source.Key != "" {
		// Older import maps can explicitly parse ordinary JSON held in a text field.
		return supportedACFMappedScalar(source, mapped) ||
			(!mapped.PostObject && source.Type == "text" && mapped.Kind == "json")
	}
	// WXR-only mappings support scalar conversions. A reference needs a
	// Local JSON definition to distinguish an article from a media version.
	if mapped.PostObject {
		return false
	}
	switch mapped.Kind {
	case "text", "integer", "decimal", "boolean", "date", "json":
		return true
	}
	return false
}

func (run *wordpressRun) preflight(ctx context.Context, input io.Reader) error {
	mapping, report, relations := run.mapping, run.report, run.relations
	digest := sha256.New()
	type routeKey struct {
		garden uuid.UUID
		path   string
	}
	routes := map[routeKey]int64{}
	type translation struct {
		typeID   uuid.UUID
		gardenID uuid.UUID
		locales  map[string]bool
	}
	groups := map[string]translation{}
	seen := map[string]bool{}
	excluded := newScreenCheckpointCheck(run.target, run.opts.SiteID, mapping.SourceKey)
	var visitTerm func(wxrTermDefinition) error
	if relations != nil && relations.taxonomies != nil {
		visitTerm = func(term wxrTermDefinition) error {
			if err := ctx.Err(); err != nil {
				return err
			}
			return relations.taxonomies.addDefinition(term)
		}
	}
	err := scanWXRWithLimit(io.TeeReader(input, digest), &report.Inventory, func(id int64, item sourceItem) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		idText := strconv.FormatInt(id, 10)
		override, exists := mapping.Items[idText]
		route, destination, inScreen, screenErr := mapping.selectRoute(item)
		report.Inventory.ACFScreens[item.Type].observe(id, inScreen, screenErr, override.PublishPath, destination.TypeID)
		if relations != nil && relations.index != nil {
			relations.sources[id] = sourcePost{kind: item.Type, typeID: destination.TypeID, status: item.Status,
				protected: item.Protected, excluded: route.kind != "" && !inScreen, malformed: screenErr != nil}
			if relations.taxonomies != nil && screenErr == nil && articleType(item.Type) && !item.Protected {
				relations.taxonomies.addAssignments(id, item.Terms)
			}
			if inScreen {
				relations.indexDependencies(id, item, route, destination, run.attachments, run.opts.ImportAttachment != nil)
			}
		}
		if route.kind != "" && !inScreen {
			// All per-item mappings are seen, but only eligible items can
			// reserve a route or a translation-group locale in this pass.
			if exists {
				seen[idText] = true
			}
			if screenErr != nil {
				return nil
			}
			return excluded.add(ctx, id)
		}
		if !exists {
			return nil
		}
		seen[idText] = true
		if route.kind == "" {
			return fmt.Errorf("WXR item %d has a per-item mapping but its type is unmapped", id)
		}
		locale := destinationLocale(destination, override)
		gardenID, layout, _, err := run.resolveGarden(destination, override)
		if err != nil {
			return fmt.Errorf("WXR item %d: %w", id, err)
		}
		if override.Group != "" {
			prior, exists := groups[override.Group]
			if exists && (prior.typeID != destination.TypeID || prior.gardenID != gardenID || prior.locales[locale]) {
				return fmt.Errorf("WXR item %d has a conflicting locale, type, or garden in translation group %q", id, override.Group)
			}
			if !exists {
				prior = translation{destination.TypeID, gardenID, map[string]bool{}}
			}
			prior.locales[locale] = true
			groups[override.Group] = prior
		}
		if override.PublishPath != "" {
			path, err := storage.NormalizeWordPressRouteForHost(layout, locale, override.PublishPath, run.gardenHostRoot(gardenID))
			if err != nil {
				return fmt.Errorf("invalid approved route for WXR item %d: %w", id, err)
			}
			rk := routeKey{garden: gardenID, path: path}
			if prior := routes[rk]; prior != 0 {
				return fmt.Errorf("WXR items %d and %d have conflicting approved routes", prior, id)
			}
			routes[rk] = id
		}
		return nil
	}, nil, run.index, visitTerm, false, run.opts.MaxWXRBytes)
	if err != nil {
		return err
	}
	if err := excluded.flush(ctx); err != nil {
		return err
	}
	run.excludedCheckpoints = excluded.existing
	if relations != nil {
		relations.excludedCheckpoints = excluded.existing
		relations.destinations = run.destinations
		relations.removeExcludedDependencies()
		if relations.taxonomies != nil {
			relations.taxonomies.finalize()
		}
	}
	report.FileSHA256 = hex.EncodeToString(digest.Sum(nil))
	if len(mapping.Items) > len(seen) {
		report.Inventory.Unsupported["mapping_items_absent_from_export"] = len(mapping.Items) - len(seen)
	}
	return nil
}

type wordpressRun struct {
	taxonomyLocales     map[string]map[string]localizedTaxonomy
	index               *wxrItemIndex
	attachments         map[string]verifiedAttachment
	target              Target
	mapping             Mapping
	definitions         map[mappingRoute]acfDefinitions
	destinations        map[string]map[uuid.UUID]bool
	excludedCheckpoints map[int64]uuid.UUID
	plans               map[mappingRoute]*acfPlan
	corePosts           map[mappingRoute]bool
	opts                Options
	report              *Report
	relations           *postObjectImport
}

func (run *wordpressRun) applyOne(ctx context.Context, id int64, item sourceItem) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if run.opts.ImportAttachment != nil && item.Type == "attachment" {
		return nil
	}
	in, err := run.prepare(id, item)
	if err != nil || in == nil {
		return err
	}
	result, err := run.target.ImportWordPressItem(ctx, *in)
	return run.recordWrite(id, result, err)
}

func (run *wordpressRun) prepare(id int64, item sourceItem) (*storage.WordPressImportInput, error) {
	mapping, opts, report := run.mapping, run.opts, run.report
	drop := func(outcome, reason string) (*storage.WordPressImportInput, error) {
		report.record(ItemResult{ExternalID: id, Outcome: outcome, Reason: reason})
		run.relations.markFailed(id)
		return nil, nil
	}
	route, destination, inScreen, err := mapping.selectRoute(item)
	if route.kind == "" || !articleType(item.Type) {
		return drop("skipped", "unmapped or non-article WordPress type")
	}
	if err != nil {
		return drop("rejected", err.Error())
	}
	if !inScreen {
		if prior := run.excludedCheckpoints[id]; run.destinations[item.Type][prior] {
			return drop("conflict", "outside the matched ACF screen with a prior import in this destination type; review the existing draft or publication")
		}
		if mapping.Items[strconv.FormatInt(id, 10)].PublishPath != "" {
			return drop("conflict", "approved publication path targets an item outside the matched ACF screen")
		}
		return drop("skipped", "outside the matched ACF screen")
	}
	if !importableStatus(item.Status) {
		return drop("skipped", "unsupported WordPress status")
	}
	if item.excerptAmbiguous {
		return drop("rejected", "WordPress excerpt contains conflicting values or nested XML")
	}
	if item.stickyInvalid {
		return drop("rejected", "WordPress is_sticky must contain a consistent 0 or 1 without nested XML")
	}
	item.nativeSticky = item.Sticky && run.corePosts[route]
	if item.Sticky && !item.nativeSticky {
		report.Inventory.Unsupported["wordpress_sticky_source_retained"]++
	}
	excerpt, err := wordpressExcerpt(item.Excerpt)
	if err != nil || !content.ValidExcerpt(excerpt) {
		return drop("rejected", "WordPress excerpt does not fit the native plain-text format")
	}
	if strings.TrimSpace(excerpt) != "" {
		item.nativeExcerpt = excerpt
	}
	if item.nativeExcerpt != item.Excerpt {
		report.Inventory.Unsupported["wordpress_excerpt_source_retained"]++
	}
	if report.Attribution == nil {
		report.Attribution = new(WordPressAttributionReport)
	}
	attribution, creatorIssue, badDate := report.Attribution.resolve(item, mapping.Authors)
	if creatorIssue != "" {
		return drop("conflict", creatorIssue)
	}
	var featuredImage *uuid.UUID
	if opts.FeaturedImages {
		image, issue := resolveFeaturedImage(item, run.attachments)
		if issue != nil {
			report.Inventory.Unsupported[issue.counter]++
			return drop(issue.outcome, issue.reason)
		}
		featuredImage = image
		if image != nil {
			const counter = "featured_attachment_references"
			switch report.Inventory.Unsupported[counter] {
			case 0: // A post-object transaction replay has its own empty report.
			case 1:
				delete(report.Inventory.Unsupported, counter)
			default:
				report.Inventory.Unsupported[counter]--
			}
		}
	}
	idText := strconv.FormatInt(id, 10)
	override := mapping.Items[idText]
	namespace := uuid.NewSHA1(opts.SiteID, []byte("pressprout:wordpress-blocks:"+mapping.SourceKey+":"+idText))
	var inline *inlineImageConversion
	if opts.InlineImages {
		inline = &inlineImageConversion{attachments: run.attachments, counters: report.Inventory.Unsupported}
	}
	var lists *listConversion
	if opts.ConvertLists {
		lists = new(listConversion)
	}
	locale := destinationLocale(destination, override)
	seo := convertWordPressSEOWithAttachments(opts.SEOProvider, locale, item, run.attachments)
	var metadata *content.SEO
	if seo.Metadata != (content.SEO{}) {
		metadata = &seo.Metadata
	}
	body, converted, unavailable, err := convertBody(namespace, item, inline, metadata, lists)
	if err != nil {
		return nil, fmt.Errorf("convert WXR item %d: %w", id, err)
	}
	report.Inventory.Blocks["converted_native"] += converted
	if unavailable != 0 {
		report.Inventory.Unsupported["inert_body_fragments"] += unavailable
	}
	unconvertedLists := 0
	if lists != nil {
		unconvertedLists = lists.record(&report.Inventory)
	}
	if inline != nil {
		if inline.converted != 0 {
			report.Inventory.Blocks["converted_inline_images"] += inline.converted
		}
		if inline.conflict != "" {
			return drop("conflict", inline.conflict)
		}
	}
	var targets []storage.WordPressPostTarget
	plan := run.plans[route]
	resolver := run.relations.resolver(route, &targets)
	values, unresolved, err := materializeFields(namespace, item, destination.Fields, run.definitions[route], plan, run.attachments, resolver)
	if unresolved != 0 {
		report.Inventory.Unsupported["acf_unmapped_values"] += unresolved
		if plan != nil {
			report.Inventory.Unsupported["acf_unresolved_references"] += unresolved
		}
	}
	if err != nil {
		if errors.Is(err, errACFAttachmentKind) {
			report.Inventory.Unsupported["acf_attachment_type_mismatch"]++
			return drop("conflict", err.Error())
		}
		if errors.Is(err, errACFAttachmentUnmapped) {
			report.Inventory.Unsupported["acf_unmapped_attachments"]++
			return drop("conflict", err.Error())
		}
		if errors.Is(err, errACFPostTaxonomyMismatch) {
			report.Inventory.Unsupported["acf_post_taxonomy_mismatch"]++
			report.Inventory.Unsupported["acf_unresolved_post_objects"]++
			return drop("conflict", err.Error())
		}
		if errors.Is(err, errACFPostObjectUnmapped) {
			report.Inventory.Unsupported["acf_unresolved_post_objects"]++
			return drop("conflict", err.Error())
		}
		if errors.Is(err, errACFReferenceListInvalid) {
			report.Inventory.Unsupported["acf_invalid_reference_lists"]++
		}
		return drop("rejected", err.Error())
	}
	gardenID, layout, suggestPath, err := run.resolveGarden(destination, override)
	if err != nil {
		return drop("rejected", err.Error())
	}
	var path string
	holdHistorical := false
	if opts.Publish && item.Status == "publish" && item.Password == "" && override.PublishPath == "" && suggestPath != nil {
		published := attribution.PublishedAt
		if published.IsZero() {
			published = time.Now()
		}
		if suggested, err := suggestPath(destination.TypeID, locale, item.Slug, published); err == nil {
			if normalized, err := storage.NormalizeWordPressRouteForHost(layout, locale, suggested, run.gardenHostRoot(gardenID)); err == nil {
				override.PublishPath = normalized
				report.SuggestedPaths++
			}
		}
	}
	hostID := gardenID
	if hostID == uuid.Nil {
		hostID = opts.HostID
	}
	if opts.Publish && item.Status == "publish" && item.Password == "" && override.PublishPath != "" {
		if hostID == uuid.Nil {
			return drop("rejected", "publication requires a destination host or garden")
		}
		holdHistorical = badDate
		if unconvertedLists > 0 {
			report.ListsPublicationHeld++
			if len(report.ListsPublicationHeldIDs) < maxDuplicatePostIDExamples {
				report.ListsPublicationHeldIDs = append(report.ListsPublicationHeldIDs, id)
			}
		}
		if seo.BlockPublication {
			// Keep the draft editable and leave any previous public revision selected.
			report.PublicationHeld++
		} else if !badDate && unconvertedLists == 0 {
			path = override.PublishPath
		}
	} else if opts.Publish {
		report.Inventory.Unsupported["not_approved_for_publication"]++
	}
	draft := storage.CreateDraftInput{SiteID: opts.SiteID, GardenID: gardenID, TypeID: destination.TypeID, OwnerID: opts.ActorID, EditorID: opts.ActorID,
		Locale: locale, Title: item.Title, Slug: item.Slug, Body: body, Values: values, FeaturedImageVersionID: featuredImage}
	termTargets, matchedTerms, err := mappedWordPressTerms(run.taxonomyLocales[draft.Locale], item.Terms)
	if err != nil {
		report.Inventory.Unsupported["taxonomy_assignments_unresolved"]++
		return drop("conflict", err.Error())
	}
	if termTargets != nil {
		draft.TermIDs = make([]uuid.UUID, len(termTargets))
		for i, term := range termTargets {
			draft.TermIDs[i] = term.TermID
		}
		report.MappedTermAssignments += matchedTerms
		if remaining := report.Inventory.Unsupported["taxonomy_assignments"] - matchedTerms; remaining > 0 {
			report.Inventory.Unsupported["taxonomy_assignments"] = remaining
		} else {
			delete(report.Inventory.Unsupported, "taxonomy_assignments")
		}
	}
	// Storage reconciles term bindings and private focus in the checkpoint
	// transaction. This hash still includes the retained source document, so
	// replaying the same historical export can backfill focus without a revision.
	fingerprint, err := importFingerprint(draft, plan != nil || run.relations.hasSelectors(route))
	if err != nil {
		return nil, fmt.Errorf("fingerprint WXR item %d: %w", id, err)
	}
	if holdHistorical {
		report.Attribution.HistoricalPublicationHeld++
		if len(report.Attribution.HistoricalPublicationHeldIDs) < maxDuplicatePostIDExamples {
			report.Attribution.HistoricalPublicationHeldIDs = append(report.Attribution.HistoricalPublicationHeldIDs, id)
		}
	}
	if attribution.AuthorID != uuid.Nil {
		report.Attribution.AuthorMappingsRequested++
	}
	if !attribution.PublishedAt.IsZero() {
		report.Attribution.HistoricalDatesRequested++
	}
	return &storage.WordPressImportInput{SourceKey: mapping.SourceKey, ExternalID: id, GroupKey: override.Group,
		Fingerprint: fingerprint, Draft: draft, PublishPath: path, HostID: hostID, ModifiedAt: wordPressModifiedDate(item), PostTargets: targets,
		TermTargets: termTargets, FeaturedImages: opts.FeaturedImages, ConvertLists: opts.ConvertLists, ListsIncomplete: unconvertedLists > 0,
		SEOProvider: opts.SEOProvider, SEOFocus: seo.Focus, Attribution: attribution}, nil
}

func (run *wordpressRun) recordWrite(id int64, result storage.WordPressImportResult, err error) error {
	report := run.report
	if err != nil {
		run.relations.markFailed(id)
	}
	switch {
	case errors.Is(err, storage.ErrReviewRequired):
		report.record(ItemResult{ExternalID: id, Outcome: "conflict", Reason: "the imported revision requires editorial review approval before publication"})
	case errors.Is(err, storage.ErrImportListsRequired):
		report.record(ItemResult{ExternalID: id, Outcome: "conflict", Reason: "list conversion was previously enabled; set convert_lists in the mapping or pass --lists"})
	case errors.Is(err, storage.ErrImportSEOProviderRequired):
		report.record(ItemResult{ExternalID: id, Outcome: "conflict", Reason: "previously imported with SEO conversion; set seo_provider in the mapping or pass --seo-provider"})
	case errors.Is(err, storage.ErrImportEdited):
		report.record(ItemResult{ExternalID: id, Outcome: "conflict", Reason: "target was edited or the identity mapping changed since the previous import"})
	case errors.Is(err, storage.ErrConflict):
		report.record(ItemResult{ExternalID: id, Outcome: "conflict", Reason: "target identity or route is already claimed"})
	case errors.Is(err, storage.ErrInvalid), errors.Is(err, storage.ErrNotFound):
		report.record(ItemResult{ExternalID: id, Outcome: "rejected", Reason: err.Error()})
	case err != nil:
		return fmt.Errorf("materialize WXR item %d: %w", id, err)
	default:
		report.record(ItemResult{ExternalID: id, Outcome: result.Action, Result: &result})
		if result.Published {
			report.Published++
		}
		if result.SEOFocusUpdated {
			report.SEOFocusUpdated++
		}
		if result.PreviousPublic {
			report.Inventory.Unsupported["previous_public_revision_retained"]++
		}
	}
	return nil
}

func importFingerprint(draft storage.CreateDraftInput, includeTitleAndSlug bool) ([32]byte, error) {
	document := struct {
		Title                  *string              `json:"title,omitempty"`
		Slug                   *string              `json:"slug,omitempty"`
		Body                   json.RawMessage      `json:"body"`
		Values                 []storage.FieldValue `json:"values"`
		FeaturedImageVersionID *uuid.UUID           `json:"featured_image_version_id,omitempty"`
	}{Body: draft.Body, Values: draft.Values, FeaturedImageVersionID: draft.FeaturedImageVersionID}
	// Keep the legacy scalar-only checkpoint format. Nested and post object
	// mappings include localized titles and slugs in the authored content.
	if includeTitleAndSlug {
		document.Title, document.Slug = &draft.Title, &draft.Slug
	}
	raw, err := json.Marshal(document)
	return sha256.Sum256(raw), err
}

func (r *Report) record(item ItemResult) {
	r.Outcomes[item.Outcome]++
	needsReview := item.Outcome == "conflict" || item.Outcome == "rejected"
	if len(r.Details) < maxReportDetails {
		r.Details = append(r.Details, item)
		if !needsReview {
			r.lastOrdinaryDetail = len(r.Details)
		}
		return
	}
	r.OmittedDetails++
	if !needsReview || r.lastOrdinaryDetail == 0 {
		return
	}
	// Evict the last ordinary detail. Every following detail is already
	// a conflict or rejection, so shifting them preserves traversal order.
	slot := r.lastOrdinaryDetail - 1
	copy(r.Details[slot:], r.Details[slot+1:])
	r.Details[len(r.Details)-1] = item
	r.lastOrdinaryDetail = 0
	for i := slot - 1; i >= 0; i-- {
		if outcome := r.Details[i].Outcome; outcome != "conflict" && outcome != "rejected" {
			r.lastOrdinaryDetail = i + 1
			break
		}
	}
}

func canonicalLocale(raw string) string {
	if raw == "" || len(raw) > 35 || strings.ContainsAny(raw, "_ \t\r\n") {
		return ""
	}
	tag, err := language.Parse(raw)
	if err != nil || len(tag.String()) > 35 {
		return ""
	}
	return tag.String()
}

func destinationLocale(target TypeMapping, override ItemMapping) string {
	if override.Locale != "" {
		return canonicalLocale(override.Locale)
	}
	return canonicalLocale(target.Locale)
}

func importableStatus(status string) bool {
	switch status {
	case "publish", "draft", "pending", "private", "future":
		return true
	}
	return false
}

func articleType(kind string) bool {
	switch kind {
	case "attachment", "revision", "nav_menu_item", "custom_css", "customize_changeset", "wp_template", "wp_template_part", "wp_navigation", "wp_global_styles":
		return false
	}
	return !strings.HasPrefix(kind, "acf-")
}
