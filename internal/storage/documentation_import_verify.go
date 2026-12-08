package storage

import (
	"context"
	"database/sql"
	jsonv2 "encoding/json/v2"
	"errors"
	"strings"

	"github.com/google/uuid"
	"github.com/RCooLeR/Pressprout/internal/docbundle"
)

// clearDocumentationImportContent belongs to the native purge transaction.
// Logical identity and hashes survive, but no title/body/override payload does.
func (s *Store) clearDocumentationImportContent(ctx context.Context, tx *sql.Tx, site, content uuid.UUID) error {
	_, err := tx.ExecContext(ctx, s.bind(`UPDATE documentation_import_editions SET source_document=NULL,override_paths=NULL,purged=TRUE
		WHERE site_id=? AND content_id=?`), s.id(site), s.id(content))
	return err
}

type documentationReleaseKey struct {
	site    uuid.UUID
	release string
}

// VerifyDocumentationImports checks persisted import history for native backup
// and recovery. It rejects retained purged content, resurrected IDs, dangling
// live mappings, incompatible native groups and malformed historical receipts.
// Review status or evidence quality are not inferred from these storage checks.
func (s *Store) VerifyDocumentationImports(ctx context.Context) error {
	releases := map[documentationReleaseKey]documentationReleaseState{}
	rows, err := s.db.QueryContext(ctx, `SELECT site_id,software_release,type_id,docs_revision,bundle_digest,source_commit,generation FROM documentation_import_releases`)
	if err != nil {
		return err
	}
	for rows.Next() {
		var key documentationReleaseKey
		var state documentationReleaseState
		if err := rows.Scan(&key.site, &key.release, &state.TypeID, &state.DocsRevision, &state.BundleDigest, &state.SourceCommit, &state.Generation); err != nil {
			rows.Close()
			return err
		}
		bundle := docbundle.Bundle{Format: docbundle.Format, Version: docbundle.Version, SoftwareRelease: key.release,
			DocsRevision: state.DocsRevision, SourceCommit: state.SourceCommit, RequiredLocales: []string{"en"},
			Topics: []docbundle.Topic{{ID: "verification", FactsSHA256: strings.Repeat("0", 64)}}, Editions: []docbundle.Edition{}}
		if key.site == uuid.Nil || state.TypeID == uuid.Nil || state.Generation < 1 || !promotionHash(state.BundleDigest) || docbundle.Validate(bundle, docbundle.Draft) != nil {
			rows.Close()
			return errors.New("invalid documentation release import history")
		}
		releases[key] = state
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return err
	}
	var invalid bool
	if err := s.db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM documentation_import_editions e
		JOIN documentation_import_releases r ON r.site_id=e.site_id AND r.software_release=e.software_release
		LEFT JOIN content_items i ON i.content_id=e.content_id
		WHERE (e.purged=TRUE AND (e.source_document IS NOT NULL OR e.override_paths IS NOT NULL OR i.content_id IS NOT NULL))
		OR (e.purged=FALSE AND (e.source_document IS NULL OR e.override_paths IS NULL OR i.content_id IS NULL OR i.site_id<>e.site_id OR i.type_id<>r.type_id OR i.locale<>e.locale)))`).Scan(&invalid); err != nil {
		return err
	}
	if invalid {
		return errors.New("documentation import contains retained purged payload, resurrected IDs or invalid live mappings")
	}
	if err := s.db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM documentation_import_editions e
		JOIN content_items i ON i.site_id=e.site_id AND i.content_id=e.content_id WHERE e.purged=FALSE
		GROUP BY e.site_id,e.software_release,e.topic_id HAVING COUNT(DISTINCT i.translation_group_id)>1)`).Scan(&invalid); err != nil {
		return err
	}
	if invalid {
		return errors.New("documentation editions do not share their native topic translation group")
	}
	rows, err = s.db.QueryContext(ctx, `SELECT site_id,software_release,topic_id,locale,content_id,docs_revision,facts_digest,source_document,override_paths,purged FROM documentation_import_editions`)
	if err != nil {
		return err
	}
	for rows.Next() {
		var key documentationReleaseKey
		var topic, locale string
		var state documentationEditionState
		if err := rows.Scan(&key.site, &key.release, &topic, &locale, &state.ContentID, &state.DocsRevision, &state.FactsDigest, &state.Source, &state.Overrides, &state.Purged); err != nil {
			rows.Close()
			return err
		}
		release, found := releases[key]
		if !found || state.ContentID == uuid.Nil || state.DocsRevision < 1 || state.DocsRevision > release.DocsRevision || !promotionHash(state.FactsDigest) {
			rows.Close()
			return errors.New("invalid documentation edition import history")
		}
		// Validate identity even for tombstones without reconstructing purged text.
		bundle := docbundle.Bundle{Format: docbundle.Format, Version: docbundle.Version, SoftwareRelease: key.release,
			DocsRevision: state.DocsRevision, SourceCommit: release.SourceCommit, RequiredLocales: []string{locale},
			Topics: []docbundle.Topic{{ID: topic, FactsSHA256: state.FactsDigest}}, Editions: []docbundle.Edition{}}
		if err := docbundle.Validate(bundle, docbundle.Draft); err != nil {
			rows.Close()
			return errors.New("invalid documentation edition identity")
		}
		if state.Purged {
			continue
		}
		var source documentationSourceDocument
		var overrides []string
		if len(state.Source) > docbundle.MaxEditionBytes || len(state.Overrides) > 128<<10 ||
			jsonv2.Unmarshal(state.Source, &source, jsonv2.RejectUnknownMembers(true)) != nil || jsonv2.Unmarshal(state.Overrides, &overrides) != nil {
			rows.Close()
			return errors.New("invalid documentation source baseline")
		}
		bundle.Editions = []docbundle.Edition{{TopicID: topic, Locale: locale, Title: source.Title, Body: source.Body, FactsSHA256: state.FactsDigest, Status: docbundle.DraftStatus}}
		if err := docbundle.Validate(bundle, docbundle.Draft); err != nil {
			rows.Close()
			return errors.New("invalid native documentation source baseline")
		}
		seen := map[string]bool{}
		for _, key := range overrides {
			if !documentationOverridePath(key) || seen[key] {
				rows.Close()
				return errors.New("invalid documentation local override history")
			}
			seen[key] = true
		}
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return err
	}
	rows, err = s.db.QueryContext(ctx, `SELECT site_id,fingerprint,receipt FROM documentation_import_receipts`)
	if err != nil {
		return err
	}
	for rows.Next() {
		var site uuid.UUID
		var digest string
		var raw []byte
		if err := rows.Scan(&site, &digest, &raw); err != nil {
			rows.Close()
			return err
		}
		var receipt DocumentationImportReceipt
		if site == uuid.Nil || !promotionHash(digest) || len(raw) > 64<<10 ||
			jsonv2.Unmarshal(raw, &receipt, jsonv2.RejectUnknownMembers(true)) != nil || !promotionHash(receipt.PlanSHA256) || !promotionHash(receipt.BundleSHA256) || len(receipt.Entries) == 0 || len(receipt.Entries) > MaxContentPackageItems {
			rows.Close()
			return errors.New("invalid documentation import receipt")
		}
		release, found := releases[documentationReleaseKey{site, receipt.SoftwareRelease}]
		if !found || receipt.DocsRevision < 1 || receipt.DocsRevision > release.DocsRevision {
			rows.Close()
			return errors.New("documentation receipt references an unknown release revision")
		}
		seen := map[string]bool{}
		for _, entry := range receipt.Entries {
			if entry.ContentID == uuid.Nil || entry.TranslationGroupID == uuid.Nil || entry.Revision < 1 || entry.Version < 1 || seen[entry.Locale] {
				rows.Close()
				return errors.New("invalid documentation import receipt entry")
			}
			identity := docbundle.Bundle{Format: docbundle.Format, Version: docbundle.Version, SoftwareRelease: receipt.SoftwareRelease,
				DocsRevision: receipt.DocsRevision, SourceCommit: release.SourceCommit, RequiredLocales: []string{entry.Locale},
				Topics: []docbundle.Topic{{ID: receipt.TopicID, FactsSHA256: strings.Repeat("0", 64)}}, Editions: []docbundle.Edition{}}
			if docbundle.Validate(identity, docbundle.Draft) != nil {
				rows.Close()
				return errors.New("invalid documentation import receipt identity")
			}
			seen[entry.Locale] = true
		}
	}
	err = rows.Err()
	rows.Close()
	return err
}

func documentationOverridePath(key string) bool {
	if key == "title" || key == "body" || key == "body.order" || key == "body.meta" {
		return true
	}
	id, ok := strings.CutPrefix(key, "body.blocks.")
	parsed, err := uuid.Parse(id)
	return ok && err == nil && parsed != uuid.Nil && parsed.String() == id
}
