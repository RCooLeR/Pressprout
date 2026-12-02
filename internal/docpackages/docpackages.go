package docpackages

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	jsonv2 "encoding/json/v2"
	"errors"
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/google/uuid"
	"pressprout/internal/docbundle"
	"pressprout/internal/storage"
)

// Options describe one topic and one phase of an offline package conversion.
// The receipt is operator-supplied data, not an authentication assertion.
type Options struct {
	SourceID                   uuid.UUID
	Schema                     storage.SchemaEnvelope
	Bundle                     docbundle.Bundle
	Topic, AnchorLocale, Phase string
	Locales                    []string
	AnchorReceipt              *storage.ContentPromotionReceipt
	ReleaseReady               bool
}

type Output struct {
	Package storage.ContentPackage
	Targets []storage.ContentPromotionTarget
}

// EntryID is stable for a repository, release, topic and locale. JSON tuple
// encoding avoids ambiguous delimiters and intentionally excludes correction revision.
func EntryID(source uuid.UUID, release, topic, locale string) uuid.UUID {
	raw, _ := json.Marshal([]string{release, topic, locale})
	return uuid.NewSHA1(source, append([]byte("pressprout.docs-content.entry.v1:"), raw...))
}

func fieldValueID(entry, field uuid.UUID) uuid.UUID {
	return uuid.NewSHA1(entry, []byte("pressprout.docs-content.field.v1:"+field.String()))
}

// Build validates one authored topic and constructs a normal v3 package and
// the standard destination targets. It performs no network or site mutations.
func Build(in Options) (Output, error) {
	fail := func(message string) (Output, error) { return Output{}, errors.New(message) }
	if in.SourceID == uuid.Nil {
		return fail("source-id must be a nonzero UUID")
	}
	mode := docbundle.Draft
	if in.ReleaseReady {
		mode = docbundle.ReleaseReady
	}
	if err := docbundle.Validate(in.Bundle, mode); err != nil {
		return Output{}, fmt.Errorf("documentation: %w", err)
	}
	if !docbundle.ValidTopicID(in.Topic) {
		return fail("invalid topic")
	}
	if in.Phase != "anchor" && in.Phase != "editions" {
		return fail("phase must be anchor or editions")
	}
	if (in.Phase == "anchor" && (in.AnchorReceipt != nil || len(in.Locales) != 0)) || (in.Phase == "editions" && in.AnchorReceipt == nil) {
		return fail("anchor receipt and locale selection are valid only for editions")
	}
	def, err := in.Schema.Destination(in.Schema.Definition.SiteID, uuid.Nil)
	if err != nil {
		return Output{}, fmt.Errorf("destination schema: %w", err)
	}
	if storage.ValidateEditorialTypeKey(def.Namespace) != nil || storage.ValidateEditorialTypeKey(def.Key) != nil {
		return fail("schema type identity is not portable")
	}
	byKey := make(map[string]storage.FieldDefinition)
	for _, field := range def.Fields {
		if field.ParentID == uuid.Nil && (field.Key == "topic_id" || field.Key == "software_release") {
			if _, exists := byKey[field.Key]; exists {
				return fail("schema repeats required metadata")
			}
			if field.Kind != "text" || !field.Required || field.TranslationPolicy != storage.TranslationShared || field.Conditions != "" || field.Choices != "" || field.ChoiceList || field.TextEditor == "color" || field.EditRoles != "" || field.HideWhenRestricted {
				return fail("metadata fields must be unrestricted required shared text")
			}
			byKey[field.Key] = field
		} else if field.Required || field.MinRows > 0 || field.LayoutMinRows > 0 {
			return fail("schema has additional required fields")
		}
	}
	topicField, ok := byKey["topic_id"]
	if !ok {
		return fail("schema is missing topic_id")
	}
	releaseField, ok := byKey["software_release"]
	if !ok {
		return fail("schema is missing software_release")
	}
	if topicField.MaxLength > 0 && utf8.RuneCountInString(in.Topic) > topicField.MaxLength || releaseField.MaxLength > 0 && utf8.RuneCountInString(in.Bundle.SoftwareRelease) > releaseField.MaxLength {
		return fail("metadata exceeds destination field length")
	}
	fieldJSON, err := json.Marshal(def.Fields)
	if err != nil {
		return Output{}, err
	}
	digest := sha256.Sum256(fieldJSON)
	schemaDigest := hex.EncodeToString(digest[:])
	var anchor *docbundle.Edition
	var all []docbundle.Edition
	for i := range in.Bundle.Editions {
		e := in.Bundle.Editions[i]
		if e.TopicID != in.Topic {
			continue
		}
		all = append(all, e)
		if e.Locale == in.AnchorLocale {
			copy := e
			anchor = &copy
		}
	}
	if anchor == nil {
		return fail("anchor edition is missing")
	}
	selected := []docbundle.Edition{*anchor}
	var anchorTarget *storage.ContentPromotionTranslationSource
	if in.Phase == "editions" {
		selected = nil
		wanted := make(map[string]bool, len(in.Locales))
		for _, locale := range in.Locales {
			if locale == "" || locale == in.AnchorLocale || wanted[locale] {
				return fail("invalid, repeated or anchor locale in selection")
			}
			wanted[locale] = true
		}
		filtering := len(in.Locales) > 0
		for _, edition := range all {
			if edition.Locale == in.AnchorLocale || filtering && !wanted[edition.Locale] {
				continue
			}
			selected = append(selected, edition)
			delete(wanted, edition.Locale)
		}
		if len(wanted) != 0 {
			return fail("selected edition is missing")
		}
		if len(selected) == 0 || len(selected) > 29 {
			return fail("editions must select 1 through 29 non-anchor languages")
		}
		receipt := in.AnchorReceipt
		if len(receipt.Entries) != 1 || !validDigest(receipt.Fingerprint) {
			return fail("expected a single-entry native anchor receipt")
		}
		row := receipt.Entries[0]
		if row.SourceContentID != EntryID(in.SourceID, in.Bundle.SoftwareRelease, in.Topic, in.AnchorLocale) || row.ContentID == uuid.Nil || row.Revision < 1 || row.Version < 1 {
			return fail("anchor receipt does not match the selected source edition")
		}
		anchorTarget = &storage.ContentPromotionTranslationSource{ContentID: row.ContentID, Revision: row.Revision, Version: row.Version}
	}
	slices.SortFunc(selected, func(a, b docbundle.Edition) int { return strings.Compare(a.Locale, b.Locale) })
	out := Output{Package: storage.ContentPackage{Format: "pressprout.content", Version: 3, Source: &storage.ContentPackageSource{Kind: "repository", ID: in.SourceID}}, Targets: make([]storage.ContentPromotionTarget, 0, len(selected))}
	for _, edition := range selected {
		id := EntryID(in.SourceID, in.Bundle.SoftwareRelease, in.Topic, edition.Locale)
		slug := strings.ReplaceAll(in.Bundle.SoftwareRelease+"-"+in.Topic, ".", "-") + "-" + id.String()[:8]
		doc := storage.ContentPromotionDocument{Title: edition.Title, Slug: slug, Body: slices.Clone(edition.Body), Assignments: &storage.ContentPromotionAssignments{}}
		if in.Phase == "anchor" {
			topic, release := in.Topic, in.Bundle.SoftwareRelease
			doc.Values = []storage.FieldValue{
				{ID: fieldValueID(id, topicField.ID), FieldID: topicField.ID, State: "scalar", Kind: "text", Text: &topic},
				{ID: fieldValueID(id, releaseField.ID), FieldID: releaseField.ID, Ordinal: 1, State: "scalar", Kind: "text", Text: &release},
			}
		}
		out.Package.Entries = append(out.Package.Entries, storage.ContentPackageEntry{ContentPackageSelection: storage.ContentPackageSelection{ContentID: id, Revision: in.Bundle.DocsRevision}, Namespace: def.Namespace, TypeKey: def.Key, Locale: edition.Locale, SchemaDigest: schemaDigest, Document: doc})
		out.Targets = append(out.Targets, storage.ContentPromotionTarget{SourceContentID: id, TypeID: def.TypeID, Locale: edition.Locale, TranslationSource: anchorTarget})
	}
	if _, _, err := Encode(out); err != nil {
		return Output{}, err
	}
	return out, nil
}

func validDigest(value string) bool {
	raw, err := hex.DecodeString(value)
	return err == nil && len(raw) == sha256.Size && strings.ToLower(value) == value
}

// Encode checks both bounded final artifacts before any output is opened.
func Encode(out Output) ([]byte, []byte, error) {
	if out.Package.Format != "pressprout.content" || out.Package.Version != 3 || out.Package.Source == nil || out.Package.Source.Kind != "repository" || out.Package.Source.ID == uuid.Nil || out.Package.SourceSiteID != uuid.Nil || len(out.Package.Entries) < 1 || len(out.Package.Entries) > storage.MaxContentPackageItems || len(out.Targets) != len(out.Package.Entries) {
		return nil, nil, errors.New("invalid package output")
	}
	raw, err := json.Marshal(out.Package)
	if err != nil || len(raw)+1 > storage.MaxContentPackageBytes {
		return nil, nil, errors.New("package output exceeds limit or cannot be encoded")
	}
	targets, err := json.Marshal(out.Targets)
	if err != nil || len(targets)+1 > storage.MaxContentPackageBytes {
		return nil, nil, errors.New("target output exceeds limit or cannot be encoded")
	}
	var verified storage.ContentPackage
	if err := jsonv2.Unmarshal(raw, &verified, jsonv2.RejectUnknownMembers(true)); err != nil {
		return nil, nil, fmt.Errorf("validate package output: %w", err)
	}
	var verifiedTargets []storage.ContentPromotionTarget
	if err := jsonv2.Unmarshal(targets, &verifiedTargets, jsonv2.RejectUnknownMembers(true)); err != nil {
		return nil, nil, fmt.Errorf("validate targets output: %w", err)
	}
	seen := make(map[uuid.UUID]bool, len(verified.Entries))
	for i, e := range verified.Entries {
		t := verifiedTargets[i]
		locale, localeErr := storage.CanonicalLocale(e.Locale)
		if e.ContentID == uuid.Nil || seen[e.ContentID] || e.Revision < 1 || e.BaseRevision != 0 || e.Base != nil || e.Document.Assignments == nil || !validDigest(e.SchemaDigest) || storage.ValidateEditorialTypeKey(e.Namespace) != nil || storage.ValidateEditorialTypeKey(e.TypeKey) != nil || localeErr != nil || locale != e.Locale || !json.Valid(e.Document.Body) || len(e.Document.Body) > docbundle.MaxBodyBytes || len(e.Document.Title) > 1024 || len(e.Document.Slug) > 512 || t.SourceContentID != e.ContentID || t.TypeID == uuid.Nil || t.Locale != e.Locale {
			return nil, nil, errors.New("invalid package or target entry")
		}
		if source := t.TranslationSource; source != nil && (source.ContentID == uuid.Nil || source.Revision < 1 || source.Version < 1) {
			return nil, nil, errors.New("invalid anchor precondition")
		}
		seen[e.ContentID] = true
	}
	return append(raw, '\n'), append(targets, '\n'), nil
}
