package storage

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"slices"
	"strings"

	"github.com/RCooLeR/Pressprout/internal/content"
	"github.com/RCooLeR/Pressprout/internal/docbundle"
	"github.com/google/uuid"
)

var (
	ErrDocumentationImportForbidden    = errors.New("documentation import requires an active unrestricted site operator")
	ErrDocumentationImportConflict     = errors.New("documentation import has unresolved conflicts")
	ErrDocumentationImportPrecondition = errors.New("documentation import plan changed")
)

// DocumentationImportInput selects one topic's bounded draft batch. Only title
// and body are source-owned. No publication, URL, menu or site settings are changed.
type DocumentationImportInput struct {
	SiteID, ActorID, TypeID uuid.UUID
	Bundle                  docbundle.Bundle
	TopicID                 string
	Locales                 []string
	InitialLayoutKey        string
	Choices                 map[string]map[string]string
}

type DocumentationImportPlan struct {
	PlanSHA256         string                     `json:"plan_sha256"`
	BundleSHA256       string                     `json:"bundle_sha256"`
	SoftwareRelease    string                     `json:"software_release"`
	DocsRevision       int64                      `json:"docs_revision"`
	TopicID            string                     `json:"topic_id"`
	ReleaseGeneration  int64                      `json:"release_generation"`
	SchemaVersion      int64                      `json:"schema_version"`
	TranslationGroupID uuid.UUID                  `json:"translation_group_id,omitzero"`
	Conflicts          []string                   `json:"conflicts,omitempty"`
	Entries            []DocumentationImportEntry `json:"entries"`
}

type DocumentationImportEntry struct {
	Locale             string                   `json:"locale"`
	ContentID          uuid.UUID                `json:"content_id"`
	Action             string                   `json:"action"`
	CurrentRevision    int64                    `json:"current_revision,omitempty"`
	CurrentVersion     int64                    `json:"current_version,omitempty"`
	BaseDocsRevision   int64                    `json:"base_docs_revision,omitempty"`
	Conflicts          []string                 `json:"conflicts,omitempty"`
	Changes            []ContentPromotionChange `json:"changes,omitempty"`
	LocalOverridePaths []string                 `json:"local_override_paths,omitempty"`
}

type DocumentationImportReceipt struct {
	PlanSHA256      string                     `json:"plan_sha256"`
	BundleSHA256    string                     `json:"bundle_sha256"`
	SoftwareRelease string                     `json:"software_release"`
	DocsRevision    int64                      `json:"docs_revision"`
	TopicID         string                     `json:"topic_id"`
	Entries         []DocumentationImportDraft `json:"entries"`
}

type DocumentationImportDraft struct {
	Locale             string    `json:"locale"`
	ContentID          uuid.UUID `json:"content_id"`
	TranslationGroupID uuid.UUID `json:"translation_group_id"`
	Revision           int64     `json:"revision"`
	Version            int64     `json:"version"`
}

type documentationSourceDocument struct {
	Title string          `json:"title"`
	Body  json.RawMessage `json:"body"`
}

type documentationReleaseState struct {
	TypeID                     uuid.UUID
	DocsRevision               int64
	BundleDigest, SourceCommit string
	Generation                 int64
}

type documentationEditionState struct {
	ContentID         uuid.UUID
	DocsRevision      int64
	FactsDigest       string
	Source, Overrides []byte
	Purged            bool
}

type documentationImportWork struct {
	entry    DocumentationImportEntry
	source   docbundle.Edition
	baseline documentationSourceDocument
	merged   documentationSourceDocument
	current  Snapshot
	state    documentationEditionState
	bound    bool
}

type preparedDocumentationImport struct {
	in       DocumentationImportInput
	digest   string
	editions []docbundle.Edition
}

func prepareDocumentationInput(in DocumentationImportInput) (preparedDocumentationImport, error) {
	var result preparedDocumentationImport
	if in.SiteID == uuid.Nil || in.ActorID == uuid.Nil || in.TypeID == uuid.Nil ||
		in.InitialLayoutKey != "" && !content.ValidLayoutKey(in.InitialLayoutKey) {
		return result, ErrInvalid
	}
	digest, err := docbundle.Fingerprint(in.Bundle, docbundle.Draft)
	if err != nil {
		return result, fmt.Errorf("%w: %v", ErrInvalid, err)
	}
	if !slices.ContainsFunc(in.Bundle.Topics, func(topic docbundle.Topic) bool { return topic.ID == in.TopicID }) {
		return result, ErrInvalid
	}
	wanted := map[string]bool{}
	for _, locale := range in.Locales {
		if wanted[locale] || !slices.Contains(in.Bundle.RequiredLocales, locale) {
			return result, ErrInvalid
		}
		wanted[locale] = true
	}
	for _, edition := range in.Bundle.Editions {
		if edition.TopicID == in.TopicID && (len(in.Locales) == 0 || wanted[edition.Locale]) {
			result.editions = append(result.editions, edition)
			delete(wanted, edition.Locale)
		}
	}
	if len(wanted) != 0 || len(result.editions) == 0 || len(result.editions) > MaxContentPackageItems {
		return result, ErrInvalid
	}
	slices.SortFunc(result.editions, func(a, b docbundle.Edition) int {
		if (a.Locale == "en") != (b.Locale == "en") {
			if a.Locale == "en" {
				return -1
			}
			return 1
		}
		return strings.Compare(a.Locale, b.Locale)
	})
	in.Locales = make([]string, len(result.editions))
	for index, edition := range result.editions {
		in.Locales[index] = edition.Locale
	}
	if len(in.Choices) > len(result.editions) {
		return result, ErrInvalid
	}
	for locale, choices := range in.Choices {
		if !slices.Contains(in.Locales, locale) || len(choices) > maxBodyChoices+1 {
			return result, ErrInvalid
		}
		for key, choice := range choices {
			if key == "" || len(key) > 100 || !portableText(key) || choice != "local" && choice != "source" {
				return result, ErrInvalid
			}
		}
	}
	result.in, result.digest = in, digest
	return result, nil
}

func documentationContentID(site uuid.UUID, release, topic, locale string) uuid.UUID {
	return uuid.NewSHA1(site, []byte("documentation-import:"+release+":"+topic+":"+locale))
}

func (s *Store) documentationGrant(ctx context.Context, tx *sql.Tx, in DocumentationImportInput) (UserGrant, error) {
	grant, err := s.lockSiteUserGrant(ctx, tx, in.SiteID, in.ActorID)
	if errors.Is(err, ErrNotFound) || err == nil && !grant.Access().Site(CapSettings) {
		return grant, ErrDocumentationImportForbidden
	}
	return grant, err
}

// PlanDocumentationImport reads and locks the selected native state without
// reserving identities or modifying drafts. The fingerprint is an apply precondition.
func (s *Store) PlanDocumentationImport(ctx context.Context, in DocumentationImportInput) (DocumentationImportPlan, error) {
	prepared, err := prepareDocumentationInput(in)
	if err != nil {
		return DocumentationImportPlan{}, err
	}
	if err := s.CheckReady(ctx); err != nil {
		return DocumentationImportPlan{}, err
	}
	var plan DocumentationImportPlan
	err = s.runWrite(ctx, func(tx *sql.Tx) error {
		grant, err := s.documentationGrant(ctx, tx, in)
		if err != nil {
			return err
		}
		plan, _, _, err = s.prepareDocumentationImport(ctx, tx, prepared, grant)
		return err
	})
	if err != nil {
		return DocumentationImportPlan{}, err
	}
	return plan, nil
}

func (s *Store) prepareDocumentationImport(ctx context.Context, tx *sql.Tx, prepared preparedDocumentationImport, grant UserGrant) (DocumentationImportPlan, []documentationImportWork, documentationReleaseState, error) {
	in := prepared.in
	plan := DocumentationImportPlan{BundleSHA256: prepared.digest, SoftwareRelease: in.Bundle.SoftwareRelease,
		DocsRevision: in.Bundle.DocsRevision, TopicID: in.TopicID, Entries: []DocumentationImportEntry{}}
	var release documentationReleaseState
	if err := s.lockActiveDraftType(ctx, tx, in.SiteID, in.TypeID); err != nil {
		return plan, nil, release, err
	}
	version, fields, _, err := s.draftSchema(ctx, tx, in.TypeID, uuid.Nil, 0)
	if err != nil {
		return plan, nil, release, err
	}
	plan.SchemaVersion = version
	for _, policy := range translationPolicies(fields) {
		if policy != TranslationTranslated {
			plan.Conflicts = append(plan.Conflicts, "unsupported_translation_field_policy")
			break
		}
	}
	err = tx.QueryRowContext(ctx, s.bind(`SELECT type_id,docs_revision,bundle_digest,source_commit,generation
		FROM documentation_import_releases WHERE site_id=? AND software_release=? FOR UPDATE`),
		s.id(in.SiteID), in.Bundle.SoftwareRelease).Scan(&release.TypeID, &release.DocsRevision, &release.BundleDigest, &release.SourceCommit, &release.Generation)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return plan, nil, release, err
	}
	plan.ReleaseGeneration = release.Generation
	if release.Generation > 0 {
		if release.TypeID != in.TypeID {
			plan.Conflicts = append(plan.Conflicts, "release_target_type_changed")
		}
		if in.Bundle.DocsRevision < release.DocsRevision {
			plan.Conflicts = append(plan.Conflicts, "correction_revision_regression")
		}
		if in.Bundle.DocsRevision == release.DocsRevision && prepared.digest != release.BundleDigest {
			plan.Conflicts = append(plan.Conflicts, "correction_revision_reused")
		}
		if in.Bundle.SoftwareRelease != "next" && in.Bundle.SourceCommit != release.SourceCommit {
			plan.Conflicts = append(plan.Conflicts, "software_source_changed")
		}
		if release.Generation == math.MaxInt64 {
			return plan, nil, release, ErrInvalid
		}
	}
	states := map[string]documentationEditionState{}
	var stateLocales []string
	rows, err := tx.QueryContext(ctx, s.bind(`SELECT locale,content_id,docs_revision,facts_digest,source_document,override_paths,purged
		FROM documentation_import_editions WHERE site_id=? AND software_release=? AND topic_id=? ORDER BY locale`),
		s.id(in.SiteID), in.Bundle.SoftwareRelease, in.TopicID)
	if err != nil {
		return plan, nil, release, err
	}
	for rows.Next() {
		var locale string
		var state documentationEditionState
		if err := rows.Scan(&locale, &state.ContentID, &state.DocsRevision, &state.FactsDigest, &state.Source, &state.Overrides, &state.Purged); err != nil {
			rows.Close()
			return plan, nil, release, err
		}
		states[locale] = state
		stateLocales = append(stateLocales, locale)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return plan, nil, release, err
	}
	for _, locale := range stateLocales {
		state := states[locale]
		if state.Purged {
			continue
		}
		var group, typ uuid.UUID
		var actualLocale string
		err := tx.QueryRowContext(ctx, s.bind(`SELECT translation_group_id,type_id,locale FROM content_items WHERE site_id=? AND content_id=?`),
			s.id(in.SiteID), s.id(state.ContentID)).Scan(&group, &typ, &actualLocale)
		if errors.Is(err, sql.ErrNoRows) {
			plan.Conflicts = append(plan.Conflicts, "mapped_article_missing:"+locale)
			continue
		}
		if err != nil {
			return plan, nil, release, err
		}
		if typ != in.TypeID || actualLocale != locale || plan.TranslationGroupID != uuid.Nil && plan.TranslationGroupID != group {
			plan.Conflicts = append(plan.Conflicts, "translation_group_identity_changed")
		}
		plan.TranslationGroupID = group
	}
	// All plan ordering is deterministic, including diagnostics from stored mappings.
	slices.Sort(plan.Conflicts)
	work := make([]documentationImportWork, 0, len(prepared.editions))
	for _, source := range prepared.editions {
		item := documentationImportWork{source: source, entry: DocumentationImportEntry{Locale: source.Locale}}
		item.state, item.bound = states[source.Locale]
		item.entry.ContentID = documentationContentID(in.SiteID, in.Bundle.SoftwareRelease, in.TopicID, source.Locale)
		if item.bound {
			item.entry.ContentID, item.entry.BaseDocsRevision = item.state.ContentID, item.state.DocsRevision
		}
		destGarden, err := s.resolveMediaGardenTx(ctx, tx, in.SiteID, uuid.Nil)
		if err != nil {
			return plan, nil, release, err
		}
		destTarget := TargetFor(destGarden, source.Locale, in.TypeID, in.ActorID)
		if !grant.Access().Item(CapContent, destTarget) || !grant.Access().Item(CapReadDraft, destTarget) {
			return plan, nil, release, ErrDocumentationImportForbidden
		}
		if item.state.Purged {
			item.entry.Action, item.entry.Conflicts = "blocked", []string{"destination_purged"}
			work = append(work, item)
			plan.Entries = append(plan.Entries, item.entry)
			continue
		}
		incoming, err := normalizePromotionDocument(ContentPromotionDocument{Title: source.Title, Body: source.Body})
		if err != nil {
			return plan, nil, release, err
		}
		item.baseline = documentationSourceDocument{Title: incoming.Title, Body: incoming.Body}
		t, err := s.lockPublicationVersion(ctx, tx, PublicationChange{SiteID: in.SiteID, ContentID: item.entry.ContentID, ActorID: in.ActorID}, true)
		if errors.Is(err, ErrNotFound) {
			item.entry.Action = "create"
			if item.bound {
				item.entry.Conflicts = append(item.entry.Conflicts, "destination_article_missing")
			}
			var used bool
			if err := tx.QueryRowContext(ctx, s.bind(`SELECT EXISTS(SELECT 1 FROM content_items WHERE content_id=?) OR EXISTS(SELECT 1 FROM content_purges WHERE content_id=?)`),
				s.id(item.entry.ContentID), s.id(item.entry.ContentID)).Scan(&used); err != nil {
				return plan, nil, release, err
			}
			if used {
				item.entry.Conflicts = append(item.entry.Conflicts, "destination_identity_reserved")
			}
			if plan.TranslationGroupID != uuid.Nil {
				var exists bool
				if err := tx.QueryRowContext(ctx, s.bind(`SELECT EXISTS(SELECT 1 FROM content_items WHERE site_id=? AND translation_group_id=? AND locale=?)`),
					s.id(in.SiteID), s.id(plan.TranslationGroupID), source.Locale).Scan(&exists); err != nil {
					return plan, nil, release, err
				}
				if exists {
					item.entry.Conflicts = append(item.entry.Conflicts, "unmapped_translation_edition")
				}
			}
			if _, err := validateValues(fields, nil); err != nil {
				item.entry.Conflicts = append(item.entry.Conflicts, "schema_requires_values")
			}
			if len(in.Choices[source.Locale]) > 0 {
				item.entry.Conflicts = append(item.entry.Conflicts, "choices_require_existing_draft")
			}
			item.merged = item.baseline
		} else if err != nil {
			return plan, nil, release, err
		} else {
			item.entry.Action, item.entry.CurrentRevision, item.entry.CurrentVersion = "update", t.draftRevision, t.ExpectedVersion
			if !item.bound {
				item.entry.Conflicts = append(item.entry.Conflicts, "unowned_destination_article")
			}
			if t.trashed || t.typeID != in.TypeID || t.locale != source.Locale || plan.TranslationGroupID != uuid.Nil && t.groupID != plan.TranslationGroupID {
				item.entry.Conflicts = append(item.entry.Conflicts, "destination_article_identity")
			}
			if len(item.entry.Conflicts) == 0 {
				item.current, err = s.readRevision(ctx, tx, item.entry.ContentID, in.TypeID, t.draftRevision)
				if err != nil {
					return plan, nil, release, err
				}
				if err := s.mergeDocumentationImport(&item, in.Choices[source.Locale]); err != nil {
					return plan, nil, release, err
				}
			}
		}
		work = append(work, item)
		plan.Entries = append(plan.Entries, item.entry)
	}
	// Bind the complete desired artifact and the destination/ownership snapshot.
	plan.PlanSHA256, err = promotionDigest(struct {
		SiteID, ActorID, TypeID uuid.UUID
		Layout                  string
		Choices                 map[string]map[string]string
		Plan                    DocumentationImportPlan
	}{
		in.SiteID, in.ActorID, in.TypeID, in.InitialLayoutKey, in.Choices, plan,
	})
	return plan, work, release, err
}

func (s *Store) mergeDocumentationImport(work *documentationImportWork, choices map[string]string) error {
	var baseline documentationSourceDocument
	var overrides []string
	if err := json.Unmarshal(work.state.Source, &baseline); err != nil {
		return err
	}
	if err := json.Unmarshal(work.state.Overrides, &overrides); err != nil {
		return err
	}
	before, err := normalizePromotionDocument(ContentPromotionDocument{Title: baseline.Title, Body: baseline.Body})
	if err != nil {
		return err
	}
	current, err := normalizePromotionDocument(ContentPromotionDocument{Title: work.current.Title, Body: work.current.Body})
	if err != nil {
		return err
	}
	merge := contentPromotionMerge{allowLocalReset: true, choices: choices, used: map[string]bool{}, inherited: map[string]bool{}}
	for _, key := range overrides {
		merge.inherited[key] = true
	}
	selectedTitle := merge.choose("title", rawPromotionValue(before.Title), rawPromotionValue(work.baseline.Title), rawPromotionValue(current.Title))
	if err := json.Unmarshal(selectedTitle, &work.merged.Title); err != nil {
		return err
	}
	if _, wholeBody := choices["body"]; wholeBody {
		work.merged.Body = merge.choose("body", before.Body, work.baseline.Body, current.Body)
	} else {
		work.merged.Body = merge.bodies(before.Body, work.baseline.Body, current.Body)
	}
	for key := range choices {
		if !merge.used[key] {
			merge.conflicts = append(merge.conflicts, "unknown_or_unchanged_choice:"+key)
		}
	}
	slices.Sort(merge.overrides)
	slices.Sort(merge.conflicts)
	work.entry.Changes, work.entry.LocalOverridePaths, work.entry.Conflicts = merge.changes, merge.overrides, merge.conflicts
	if bytes.Equal(rawPromotionValue(work.merged), rawPromotionValue(documentationSourceDocument{Title: current.Title, Body: current.Body})) {
		work.entry.Action = "unchanged"
	}
	if _, err := prepareRevisionBodyCeiling(work.merged.Body); err != nil {
		work.entry.Conflicts = append(work.entry.Conflicts, "merged_document_invalid")
	}
	return nil
}
