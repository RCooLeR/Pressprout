package storage

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"encoding/json/jsontext"
	jsonv2 "encoding/json/v2"
	"errors"
	"slices"

	"github.com/google/uuid"
)

// ApplyDocumentationImport rechecks the reviewed plan and atomically saves one
// topic's drafts, source baselines and request receipt. It never publishes them.
func (s *Store) ApplyDocumentationImport(ctx context.Context, in DocumentationImportInput, requestID uuid.UUID, expectedPlan string) (DocumentationImportReceipt, error) {
	if requestID == uuid.Nil || !promotionHash(expectedPlan) {
		return DocumentationImportReceipt{}, ErrInvalid
	}
	prepared, err := prepareDocumentationInput(in)
	if err != nil {
		return DocumentationImportReceipt{}, err
	}
	if err := s.CheckReady(ctx); err != nil {
		return DocumentationImportReceipt{}, err
	}
	requestDigest, err := promotionDigest(struct {
		Bundle, Topic, Plan, Layout string
		Site, Actor, Type           uuid.UUID
		Locales                     []string
		Choices                     map[string]map[string]string
	}{
		prepared.digest, in.TopicID, expectedPlan, in.InitialLayoutKey, in.SiteID, in.ActorID, in.TypeID, prepared.in.Locales, in.Choices,
	})
	if err != nil {
		return DocumentationImportReceipt{}, err
	}
	var receipt DocumentationImportReceipt
	// A first import has no release row to lock. A unique-key race rolls the
	// transaction back, then retries against the winning row/committed receipt.
	for attempt := 0; attempt < 2; attempt++ {
		err = s.runWrite(ctx, func(tx *sql.Tx) error {
			grant, err := s.documentationGrant(ctx, tx, in)
			if err != nil {
				return err
			}
			prior, exists, err := s.documentationImportReceipt(ctx, tx, in.SiteID, in.ActorID, requestID, requestDigest)
			if err != nil {
				return err
			}
			if exists {
				receipt = prior
				return nil
			}
			plan, work, release, err := s.prepareDocumentationImport(ctx, tx, prepared, grant)
			if err != nil {
				return err
			}
			// A competing retry may have committed while this caller waited for
			// the release lock. Its successful receipt precedes stale-plan checks.
			prior, exists, err = s.documentationImportReceipt(ctx, tx, in.SiteID, in.ActorID, requestID, requestDigest)
			if err != nil {
				return err
			}
			if exists {
				receipt = prior
				return nil
			}
			if plan.PlanSHA256 != expectedPlan {
				return ErrDocumentationImportPrecondition
			}
			if len(plan.Conflicts) > 0 || slices.ContainsFunc(plan.Entries, func(entry DocumentationImportEntry) bool { return len(entry.Conflicts) > 0 }) {
				return ErrDocumentationImportConflict
			}
			changed := release.Generation == 0 || release.BundleDigest != prepared.digest
			for _, item := range work {
				if item.entry.Action != "unchanged" || !documentationBaselineMatches(item, in.Bundle.DocsRevision) {
					changed = true
				}
			}
			if changed {
				if release.Generation == 0 {
					_, err = tx.ExecContext(ctx, s.bind(`INSERT INTO documentation_import_releases
						(site_id,software_release,type_id,docs_revision,bundle_digest,source_commit,generation) VALUES (?,?,?,?,?,?,1)`),
						s.id(in.SiteID), in.Bundle.SoftwareRelease, s.id(in.TypeID), in.Bundle.DocsRevision, prepared.digest, in.Bundle.SourceCommit)
				} else {
					_, err = tx.ExecContext(ctx, s.bind(`UPDATE documentation_import_releases SET docs_revision=?,bundle_digest=?,source_commit=?,generation=generation+1
						WHERE site_id=? AND software_release=?`), in.Bundle.DocsRevision, prepared.digest, in.Bundle.SourceCommit, s.id(in.SiteID), in.Bundle.SoftwareRelease)
				}
				if err != nil {
					return err
				}
			}
			receipt = DocumentationImportReceipt{PlanSHA256: expectedPlan, BundleSHA256: prepared.digest, SoftwareRelease: in.Bundle.SoftwareRelease,
				DocsRevision: in.Bundle.DocsRevision, TopicID: in.TopicID, Entries: []DocumentationImportDraft{}}
			group := plan.TranslationGroupID
			for _, item := range work {
				draft, err := s.applyDocumentationDraft(ctx, tx, in, grant, item, group)
				if err != nil {
					return err
				}
				if group == uuid.Nil {
					group = draft.TranslationGroupID
				}
				receipt.Entries = append(receipt.Entries, draft)
				if !documentationBaselineMatches(item, in.Bundle.DocsRevision) {
					if err := s.saveDocumentationBaseline(ctx, tx, in, item); err != nil {
						return err
					}
				}
				if s.provisionHook != nil {
					if err := s.provisionHook("documentation-import:after-edition"); err != nil {
						return err
					}
				}
			}
			_, err = tx.ExecContext(ctx, s.bind(`INSERT INTO documentation_import_receipts(site_id,request_id,fingerprint,actor_id,receipt) VALUES (?,?,?,?,?)`),
				s.id(in.SiteID), s.id(requestID), requestDigest, s.id(in.ActorID), string(rawPromotionValue(receipt)))
			return err
		})
		if !uniqueViolation(err) {
			break
		}
	}
	if err != nil {
		return DocumentationImportReceipt{}, err
	}
	return receipt, nil
}

func (s *Store) documentationImportReceipt(ctx context.Context, tx *sql.Tx, site, actor, request uuid.UUID, fingerprint string) (DocumentationImportReceipt, bool, error) {
	var receipt DocumentationImportReceipt
	var owner uuid.UUID
	var digest string
	var raw []byte
	err := tx.QueryRowContext(ctx, s.bind(`SELECT actor_id,fingerprint,receipt FROM documentation_import_receipts WHERE site_id=? AND request_id=?`),
		s.id(site), s.id(request)).Scan(&owner, &digest, &raw)
	if errors.Is(err, sql.ErrNoRows) {
		return receipt, false, nil
	}
	if err != nil {
		return receipt, false, err
	}
	if owner != actor || digest != fingerprint {
		return receipt, false, ErrConflict
	}
	if err := json.Unmarshal(raw, &receipt); err != nil {
		return receipt, false, err
	}
	return receipt, true, nil
}

func documentationBaselineMatches(work documentationImportWork, revision int64) bool {
	return work.bound && !work.state.Purged && work.state.DocsRevision == revision && work.state.FactsDigest == work.source.FactsSHA256 &&
		bytes.Equal(work.state.Source, documentationSourceJSON(work.baseline)) && bytes.Equal(work.state.Overrides, rawPromotionValue(work.entry.LocalOverridePaths))
}

func documentationSourceJSON(source documentationSourceDocument) []byte {
	// Bodies are validated native JSON. Avoid HTML escaping their authored text:
	// the retained baseline must obey the same body bound as the source edition.
	raw, _ := jsonv2.Marshal(source)
	canonical := jsontext.Value(raw)
	_ = canonical.Canonicalize(jsontext.CanonicalizeRawInts(false), jsontext.CanonicalizeRawFloats(false))
	return canonical
}

func (s *Store) saveDocumentationBaseline(ctx context.Context, tx *sql.Tx, in DocumentationImportInput, work documentationImportWork) error {
	base, overrides := string(documentationSourceJSON(work.baseline)), string(rawPromotionValue(work.entry.LocalOverridePaths))
	if work.bound {
		_, err := tx.ExecContext(ctx, s.bind(`UPDATE documentation_import_editions SET docs_revision=?,facts_digest=?,source_document=?,override_paths=?
			WHERE site_id=? AND software_release=? AND topic_id=? AND locale=? AND purged=FALSE`),
			in.Bundle.DocsRevision, work.source.FactsSHA256, base, overrides, s.id(in.SiteID), in.Bundle.SoftwareRelease, in.TopicID, work.source.Locale)
		return err
	}
	_, err := tx.ExecContext(ctx, s.bind(`INSERT INTO documentation_import_editions
		(site_id,software_release,topic_id,locale,content_id,docs_revision,facts_digest,source_document,override_paths,purged) VALUES (?,?,?,?,?,?,?,?,?,FALSE)`),
		s.id(in.SiteID), in.Bundle.SoftwareRelease, in.TopicID, work.source.Locale, s.id(work.entry.ContentID), in.Bundle.DocsRevision, work.source.FactsSHA256, base, overrides)
	return err
}

func (s *Store) applyDocumentationDraft(ctx context.Context, tx *sql.Tx, in DocumentationImportInput, grant UserGrant, work documentationImportWork, group uuid.UUID) (DocumentationImportDraft, error) {
	result := DocumentationImportDraft{Locale: work.source.Locale, ContentID: work.entry.ContentID, TranslationGroupID: group,
		Revision: work.entry.CurrentRevision, Version: work.entry.CurrentVersion}
	if work.entry.Action == "unchanged" {
		result.TranslationGroupID = work.current.TranslationGroupID
		return result, nil
	}
	scope := &EditorialScope{SiteID: in.SiteID}
	var snapshot Snapshot
	var err error
	if work.entry.Action == "create" {
		body, err := prepareRevisionBody(work.merged.Body)
		if err != nil {
			return result, err
		}
		draft := CreateDraftInput{SiteID: in.SiteID, TypeID: in.TypeID, ContentID: work.entry.ContentID, TranslationGroupID: group,
			OwnerID: in.ActorID, EditorID: in.ActorID, Locale: work.source.Locale, Title: work.merged.Title,
			Slug: in.Bundle.SoftwareRelease + "-" + in.TopicID, LayoutKey: in.InitialLayoutKey, Body: work.merged.Body,
			ReferenceScope: scope, FieldEditRole: grant.Role}
		if err := s.prepareDraftReferences(ctx, tx, draftReferenceWrite{site: in.SiteID, typeID: in.TypeID, content: draft.ContentID,
			locale: draft.Locale, scope: scope, fieldEditRole: grant.Role}); err != nil {
			return result, err
		}
		snapshot, err = s.createDraftFrom(ctx, tx, draft, body, nil)
	} else if work.entry.Action == "update" {
		draft := SaveDraftInput{ContentID: work.entry.ContentID, TypeID: in.TypeID, EditorID: in.ActorID, ExpectedVersion: work.entry.CurrentVersion,
			Title: work.merged.Title, Slug: work.current.Slug, Body: work.merged.Body, Values: work.current.Values,
			ReferenceScope: scope, FieldEditRole: grant.Role}
		data, err := validatedJSON(draft.Body)
		if err != nil {
			return result, err
		}
		body, err := s.prepareSavedRevisionBody(ctx, tx, draft, data)
		if err != nil {
			return result, err
		}
		if err := s.prepareDraftReferences(ctx, tx, draftReferenceWrite{site: in.SiteID, typeID: in.TypeID, content: draft.ContentID,
			source: draft.ContentID, expectedVersion: draft.ExpectedVersion, scope: scope, values: draft.Values,
			inlineImages: body.images, fieldEditRole: grant.Role}); err != nil {
			return result, err
		}
		snapshot, err = s.saveDraftWithEdition(ctx, tx, draft, body, uuid.Nil, false)
	} else {
		return result, ErrInvalid
	}
	if err != nil {
		return result, err
	}
	result.TranslationGroupID, result.Revision, result.Version = snapshot.TranslationGroupID, snapshot.Revision, snapshot.Version
	return result, nil
}
