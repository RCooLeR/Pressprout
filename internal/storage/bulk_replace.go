package storage

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/google/uuid"
)

const (
	bulkReplaceDefaultLimit = 50
	bulkReplaceMaxLimit     = 200
	bulkReplaceMaxTargets   = 200
	bulkReplaceMaxTermBytes = 500
	bulkReplaceMaxSnippets  = 3
	bulkReplaceMaxScanRows  = 1000
	bulkReplaceContextRunes = 24
)

// BulkReplaceFilter scopes a read-only bulk find-and-replace preview.
type BulkReplaceFilter struct {
	Scope         EditorialScope
	Find          string
	Replace       string
	CaseSensitive bool
	Limit         int
}

// BulkReplaceMatch summarizes literal matches found on one draft article.
type BulkReplaceMatch struct {
	ContentID  uuid.UUID `json:"content_id"`
	Version    int64     `json:"version"`
	Title      string    `json:"title"`
	Locale     string    `json:"locale"`
	GardenID   uuid.UUID `json:"garden_id"`
	MatchCount int       `json:"match_count"`
	Snippets   []string  `json:"snippets"`
}

// BulkReplacePreview reports matched drafts without mutating stored data.
type BulkReplacePreview struct {
	Find         string             `json:"find"`
	Replace      string             `json:"replace"`
	Items        []BulkReplaceMatch `json:"items"`
	TotalMatches int                `json:"total_matches"`
	Truncated    bool               `json:"truncated"`
}

// BulkReplaceTarget pins one article and its expected concurrency version.
type BulkReplaceTarget struct {
	ContentID       uuid.UUID `json:"content_id"`
	ExpectedVersion int64     `json:"expected_version"`
}

// BulkReplaceApplyInput lists the literal replacement and pinned targets to save as drafts.
type BulkReplaceApplyInput struct {
	Find          string              `json:"find"`
	Replace       string              `json:"replace"`
	CaseSensitive bool                `json:"case_sensitive"`
	Targets       []BulkReplaceTarget `json:"targets"`
}

// BulkReplaceApplyItem reports the outcome for a single target article.
type BulkReplaceApplyItem struct {
	ContentID    uuid.UUID `json:"content_id"`
	NewVersion   int64     `json:"new_version,omitempty"`
	Replacements int       `json:"replacements"`
	Status       string    `json:"status"`
	Error        string    `json:"error,omitempty"`
}

// BulkReplaceApplyResult aggregates per-article apply outcomes.
type BulkReplaceApplyResult struct {
	Updated   int                    `json:"updated"`
	Unchanged int                    `json:"unchanged"`
	Failed    int                    `json:"failed"`
	Items     []BulkReplaceApplyItem `json:"items"`
}

func validateBulkReplaceTerms(find, replace string) error {
	if find == "" {
		return fmt.Errorf("%w: find text is required", ErrInvalid)
	}
	if len(find) > bulkReplaceMaxTermBytes || len(replace) > bulkReplaceMaxTermBytes {
		return fmt.Errorf("%w: find and replace text must be at most %d bytes", ErrInvalid, bulkReplaceMaxTermBytes)
	}
	if find == replace {
		return fmt.Errorf("%w: find and replace text must differ", ErrInvalid)
	}
	if !utf8.ValidString(find) || !utf8.ValidString(replace) ||
		strings.IndexFunc(find, unicode.IsControl) >= 0 || strings.IndexFunc(replace, unicode.IsControl) >= 0 {
		return fmt.Errorf("%w: find and replace text must be valid UTF-8 without control characters", ErrInvalid)
	}
	return nil
}

type bulkReplaceCandidate struct {
	contentID     uuid.UUID
	typeID        uuid.UUID
	gardenID      uuid.UUID
	locale        string
	version       int64
	activeSchema  int64
	title         string
	body          json.RawMessage
	fieldsRaw     []byte
}

// PreviewBulkReplace inspects non-trashed drafts within filter.Scope (using
// CapContent reach) and returns bounded match previews without mutating anything.
func (s *Store) PreviewBulkReplace(ctx context.Context, filter BulkReplaceFilter) (BulkReplacePreview, error) {
	if err := validateBulkReplaceTerms(filter.Find, filter.Replace); err != nil {
		return BulkReplacePreview{}, err
	}
	if filter.Scope.SiteID == uuid.Nil {
		return BulkReplacePreview{}, ErrInvalid
	}
	limit := filter.Limit
	if limit == 0 {
		limit = bulkReplaceDefaultLimit
	}
	if limit < 1 || limit > bulkReplaceMaxLimit {
		return BulkReplacePreview{}, fmt.Errorf("%w: limit must be between 1 and %d", ErrInvalid, bulkReplaceMaxLimit)
	}
	preview := BulkReplacePreview{
		Find:    filter.Find,
		Replace: filter.Replace,
		Items:   []BulkReplaceMatch{},
	}
	reach := filter.Scope.effectiveReach()
	if reach.Empty() {
		return preview, nil
	}

	words, _ := querySearchTerms(filter.Find)
	query, args := s.bulkReplaceCandidatesSQL(filter.Scope, reach, words, bulkReplaceMaxScanRows+1)
	rows, err := s.db.QueryContext(ctx, s.bind(query), args...)
	if err != nil {
		return BulkReplacePreview{}, err
	}
	candidates := make([]bulkReplaceCandidate, 0, min(limit+1, 64))
	scanTruncated := false
	for rows.Next() {
		if len(candidates) == bulkReplaceMaxScanRows {
			scanTruncated = true
			break
		}
		var c bulkReplaceCandidate
		var body, fields []byte
		if err := rows.Scan(&c.contentID, &c.typeID, &c.gardenID, &c.locale, &c.version, &c.activeSchema, &c.title, &body, &fields); err != nil {
			rows.Close()
			return BulkReplacePreview{}, err
		}
		c.body = body
		c.fieldsRaw = fields
		candidates = append(candidates, c)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return BulkReplacePreview{}, err
	}
	rows.Close()

	type schemaKey struct {
		typeID  uuid.UUID
		version int64
	}
	schemas := make(map[schemaKey][]FieldDefinition)
	for _, c := range candidates {
		var values []FieldValue
		var defs []FieldDefinition
		if len(c.fieldsRaw) > 0 && !bytes.Equal(bytes.TrimSpace(c.fieldsRaw), []byte("[]")) {
			key := schemaKey{typeID: c.typeID, version: c.activeSchema}
			var ok bool
			defs, ok = schemas[key]
			if !ok {
				defs, err = s.retainedSchema(ctx, s.db, c.typeID, c.activeSchema)
				if err != nil {
					return BulkReplacePreview{}, err
				}
				schemas[key] = defs
			}
			values, err = decodeFieldValues(c.fieldsRaw)
			if err != nil {
				return BulkReplacePreview{}, err
			}
		}
		res := replaceDraftContent(c.title, c.body, values, defs, filter.Find, filter.Replace, filter.CaseSensitive, bulkReplaceMaxSnippets)
		if res.count == 0 {
			continue
		}
		if len(preview.Items) == limit {
			preview.Truncated = true
			break
		}
		snippets := res.snippets
		if snippets == nil {
			snippets = []string{}
		}
		preview.Items = append(preview.Items, BulkReplaceMatch{
			ContentID:  c.contentID,
			Version:    c.version,
			Title:      c.title,
			Locale:     c.locale,
			GardenID:   c.gardenID,
			MatchCount: res.count,
			Snippets:   snippets,
		})
		preview.TotalMatches += res.count
	}
	if scanTruncated {
		preview.Truncated = true
	}
	return preview, nil
}

func (s *Store) bulkReplaceCandidatesSQL(scope EditorialScope, reach Reach, words []string, scanLimit int) (string, []any) {
	if len(words) > 0 {
		page := `SELECT seed.content_id FROM content_search_terms seed WHERE seed.scope='draft' AND seed.term=?`
		args := []any{[]byte(words[0])}
		if scope.ContentID != uuid.Nil {
			page += " AND seed.content_id=?"
			args = append(args, s.id(scope.ContentID))
		}
		predicates, terms := searchWordPredicates("seed.content_id", searchDraftScope, words[1:])
		page += predicates
		args = append(args, terms...)
		page += ` AND (SELECT 1 FROM content_items i
			JOIN content_search_documents d ON d.content_id=i.content_id AND d.scope='draft'
				AND d.revision=i.draft_revision AND d.publication_generation=0
			JOIN content_types t ON t.type_id=i.type_id AND t.site_id=i.site_id AND t.provisioning_state='active'
			WHERE i.content_id=seed.content_id AND i.site_id=? AND i.trashed=FALSE`
		args = append(args, s.id(scope.SiteID))
		if scope.GardenID != uuid.Nil {
			page += " AND i.garden_id=?"
			args = append(args, s.id(scope.GardenID))
		}
		if scope.TypeID != uuid.Nil {
			page += " AND i.type_id=?"
			args = append(args, s.id(scope.TypeID))
		}
		if clause, reachArgs := s.reachWhere(reach, "i"); clause != "" {
			page += " AND " + clause
			args = append(args, reachArgs...)
		}
		page += ") IS NOT NULL ORDER BY seed.content_id LIMIT ?"
		args = append(args, scanLimit)
		query := `SELECT i.content_id,i.type_id,i.garden_id,i.locale,i.concurrency_version,t.active_schema_version,a.title,a.body,a.fields
			FROM (` + page + `) found
			JOIN content_items i ON i.content_id=found.content_id
			JOIN content_types t ON t.type_id=i.type_id AND t.site_id=i.site_id
			JOIN article_revisions a ON a.content_id=i.content_id AND a.revision=i.draft_revision
			ORDER BY found.content_id`
		return query, args
	}

	page := `SELECT i.content_id FROM content_items i
		JOIN content_types t ON t.type_id=i.type_id AND t.site_id=i.site_id AND t.provisioning_state='active'
		WHERE i.site_id=? AND i.trashed=FALSE`
	args := []any{s.id(scope.SiteID)}
	if scope.GardenID != uuid.Nil {
		page += " AND i.garden_id=?"
		args = append(args, s.id(scope.GardenID))
	}
	if scope.TypeID != uuid.Nil {
		page += " AND i.type_id=?"
		args = append(args, s.id(scope.TypeID))
	}
	if scope.ContentID != uuid.Nil {
		page += " AND i.content_id=?"
		args = append(args, s.id(scope.ContentID))
	}
	if clause, reachArgs := s.reachWhere(reach, "i"); clause != "" {
		page += " AND " + clause
		args = append(args, reachArgs...)
	}
	page += " ORDER BY i.content_id LIMIT ?"
	args = append(args, scanLimit)
	query := `SELECT i.content_id,i.type_id,i.garden_id,i.locale,i.concurrency_version,t.active_schema_version,a.title,a.body,a.fields
		FROM (` + page + `) found
		JOIN content_items i ON i.content_id=found.content_id
		JOIN content_types t ON t.type_id=i.type_id AND t.site_id=i.site_id
		JOIN article_revisions a ON a.content_id=i.content_id AND a.revision=i.draft_revision
		ORDER BY found.content_id`
	return query, args
}

// ApplyBulkReplace saves a new draft revision for each pinned target that
// contains literal matches. It never publishes and enforces per-item CapContent
// authority and CAS expected_version checks through SaveEditorialDraft.
func (s *Store) ApplyBulkReplace(ctx context.Context, authority EditorialAuthority, in BulkReplaceApplyInput) (BulkReplaceApplyResult, error) {
	if !authority.valid() {
		return BulkReplaceApplyResult{}, ErrEditorialCredentials
	}
	return applyBulkReplace(
		ctx,
		in,
		func(ctx context.Context, contentID uuid.UUID) (EditorialDraftResult, error) {
			return s.ReadEditorialDraft(ctx, authority, contentID)
		},
		func(ctx context.Context, change EditorialDraftChange) (EditorialDraftResult, error) {
			return s.SaveEditorialDraft(ctx, authority, change)
		},
	)
}

func applyBulkReplace(
	ctx context.Context,
	in BulkReplaceApplyInput,
	readDraft func(context.Context, uuid.UUID) (EditorialDraftResult, error),
	saveDraft func(context.Context, EditorialDraftChange) (EditorialDraftResult, error),
) (BulkReplaceApplyResult, error) {
	if err := validateBulkReplaceTerms(in.Find, in.Replace); err != nil {
		return BulkReplaceApplyResult{}, err
	}
	if len(in.Targets) == 0 || len(in.Targets) > bulkReplaceMaxTargets {
		return BulkReplaceApplyResult{}, fmt.Errorf("%w: supply between 1 and %d targets", ErrInvalid, bulkReplaceMaxTargets)
	}
	seen := make(map[uuid.UUID]bool, len(in.Targets))
	for _, target := range in.Targets {
		if target.ContentID == uuid.Nil || target.ExpectedVersion < 1 {
			return BulkReplaceApplyResult{}, fmt.Errorf("%w: each target requires content_id and expected_version >= 1", ErrInvalid)
		}
		if seen[target.ContentID] {
			return BulkReplaceApplyResult{}, fmt.Errorf("%w: duplicate target content_id %s", ErrInvalid, target.ContentID)
		}
		seen[target.ContentID] = true
	}

	result := BulkReplaceApplyResult{
		Items: make([]BulkReplaceApplyItem, 0, len(in.Targets)),
	}
	for _, target := range in.Targets {
		draft, err := readDraft(ctx, target.ContentID)
		if err != nil {
			if errors.Is(err, ErrEditorialCredentials) || errors.Is(err, ErrRestoreMaintenance) {
				return BulkReplaceApplyResult{}, err
			}
			status, msg := classifyBulkReplaceError(err)
			result.Failed++
			result.Items = append(result.Items, BulkReplaceApplyItem{
				ContentID: target.ContentID,
				Status:    status,
				Error:     msg,
			})
			continue
		}
		if !draft.CanEdit {
			result.Failed++
			result.Items = append(result.Items, BulkReplaceApplyItem{
				ContentID: target.ContentID,
				Status:    "forbidden",
				Error:     "insufficient permissions to edit content",
			})
			continue
		}
		if draft.Status.Version != target.ExpectedVersion {
			result.Failed++
			result.Items = append(result.Items, BulkReplaceApplyItem{
				ContentID: target.ContentID,
				Status:    "conflict",
				Error:     "version conflict",
			})
			continue
		}

		edited := replaceDraftContent(draft.Snapshot.Title, draft.Snapshot.Body, draft.Snapshot.Values, draft.ActiveFields, in.Find, in.Replace, in.CaseSensitive, 0)
		if edited.count == 0 {
			result.Unchanged++
			result.Items = append(result.Items, BulkReplaceApplyItem{
				ContentID:    target.ContentID,
				NewVersion:   draft.Status.Version,
				Replacements: 0,
				Status:       "unchanged",
			})
			continue
		}

		saved, err := saveDraft(ctx, EditorialDraftChange{
			ContentID:       target.ContentID,
			ExpectedVersion: target.ExpectedVersion,
			Title:           edited.title,
			Slug:            draft.Snapshot.Slug,
			Body:            edited.body,
			Values:          edited.values,
		})
		if err != nil {
			if errors.Is(err, ErrEditorialCredentials) || errors.Is(err, ErrRestoreMaintenance) {
				return BulkReplaceApplyResult{}, err
			}
			status, msg := classifyBulkReplaceError(err)
			result.Failed++
			result.Items = append(result.Items, BulkReplaceApplyItem{
				ContentID: target.ContentID,
				Status:    status,
				Error:     msg,
			})
			continue
		}
		result.Updated++
		result.Items = append(result.Items, BulkReplaceApplyItem{
			ContentID:    target.ContentID,
			NewVersion:   saved.Status.Version,
			Replacements: edited.count,
			Status:       "updated",
		})
	}
	return result, nil
}

func classifyBulkReplaceError(err error) (status, message string) {
	switch {
	case errors.Is(err, ErrConflict):
		return "conflict", "version conflict"
	case errors.Is(err, ErrForbidden), errors.Is(err, ErrSharedFieldsForbidden):
		return "forbidden", err.Error()
	case errors.Is(err, ErrNotFound):
		return "error", "content not found"
	default:
		return "error", err.Error()
	}
}

type draftReplacement struct {
	title    string
	body     json.RawMessage
	values   []FieldValue
	count    int
	snippets []string
}

func replaceDraftContent(title string, body json.RawMessage, values []FieldValue, fields []FieldDefinition, find, replace string, caseSensitive bool, maxSnippets int) draftReplacement {
	res := draftReplacement{
		title:  title,
		body:   body,
		values: values,
	}
	addSnippets := func(found []string) {
		for _, s := range found {
			if len(res.snippets) >= maxSnippets {
				break
			}
			res.snippets = append(res.snippets, s)
		}
	}
	remaining := func() int {
		if maxSnippets <= len(res.snippets) {
			return 0
		}
		return maxSnippets - len(res.snippets)
	}

	if nextTitle, n, snips := replaceLiteralString(title, find, replace, caseSensitive, remaining()); n > 0 {
		res.title = nextTitle
		res.count += n
		addSnippets(snips)
	}

	if nextBody, n, snips := replaceNativeBlocksBody(body, find, replace, caseSensitive, remaining()); n > 0 {
		res.body = nextBody
		res.count += n
		addSnippets(snips)
	}

	if len(values) > 0 && len(fields) > 0 {
		defs := make(map[uuid.UUID]FieldDefinition, len(fields))
		for _, f := range fields {
			defs[f.ID] = f
		}
		var cloned []FieldValue
		for i, v := range values {
			if v.State != "scalar" || v.Kind != "text" || v.Text == nil {
				continue
			}
			def, ok := defs[v.FieldID]
			if !ok || def.Retired {
				continue
			}
			nextText, n, snips := replaceLiteralString(*v.Text, find, replace, caseSensitive, remaining())
			if n == 0 {
				continue
			}
			if cloned == nil {
				cloned = make([]FieldValue, len(values))
				copy(cloned, values)
			}
			updated := nextText
			cloned[i].Text = &updated
			res.count += n
			addSnippets(snips)
		}
		if cloned != nil {
			res.values = cloned
		}
	}

	return res
}

func replaceNativeBlocksBody(raw json.RawMessage, find, replace string, caseSensitive bool, maxSnippets int) (json.RawMessage, int, []string) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || trimmed[0] != '{' {
		return raw, 0, nil
	}
	var doc map[string]json.RawMessage
	if err := json.Unmarshal(trimmed, &doc); err != nil {
		return raw, 0, nil
	}
	var format string
	var version int
	if err := json.Unmarshal(doc["format"], &format); err != nil || format != "pressprout.blocks" {
		return raw, 0, nil
	}
	if err := json.Unmarshal(doc["version"], &version); err != nil || version != 1 {
		return raw, 0, nil
	}
	var blocks []json.RawMessage
	if err := json.Unmarshal(doc["blocks"], &blocks); err != nil || len(blocks) == 0 {
		return raw, 0, nil
	}

	total := 0
	var snippets []string
	rem := func() int {
		if maxSnippets <= len(snippets) {
			return 0
		}
		return maxSnippets - len(snippets)
	}

	for i, rawBlock := range blocks {
		nextBlock, n, snips := replaceNativeBlock(rawBlock, find, replace, caseSensitive, rem())
		if n > 0 {
			blocks[i] = nextBlock
			total += n
			snippets = append(snippets, snips...)
		}
	}
	if total == 0 {
		return raw, 0, nil
	}
	encodedBlocks, err := json.Marshal(blocks)
	if err != nil {
		return raw, 0, nil
	}
	doc["blocks"] = encodedBlocks
	encodedDoc, err := json.Marshal(doc)
	if err != nil {
		return raw, 0, nil
	}
	return encodedDoc, total, snippets
}

func replaceNativeBlock(raw json.RawMessage, find, replace string, caseSensitive bool, maxSnippets int) (json.RawMessage, int, []string) {
	var block map[string]json.RawMessage
	if err := json.Unmarshal(raw, &block); err != nil {
		return raw, 0, nil
	}
	var kind string
	var version int
	if err := json.Unmarshal(block["type"], &kind); err != nil {
		return raw, 0, nil
	}
	if err := json.Unmarshal(block["version"], &version); err != nil {
		return raw, 0, nil
	}
	var attrs map[string]json.RawMessage
	if err := json.Unmarshal(block["attrs"], &attrs); err != nil {
		return raw, 0, nil
	}

	var count int
	var snippets []string
	switch kind {
	case "core.paragraph":
		if version != 1 {
			return raw, 0, nil
		}
		count, snippets = replaceJSONStringField(attrs, "text", find, replace, caseSensitive, maxSnippets)
	case "core.heading":
		if version == 1 {
			count, snippets = replaceJSONStringField(attrs, "text", find, replace, caseSensitive, maxSnippets)
		} else if version == 2 {
			nextDoc, n, snips := replaceRichTextDocument(attrs["document"], find, replace, caseSensitive, maxSnippets)
			if n > 0 {
				attrs["document"] = nextDoc
				count, snippets = n, snips
			}
		}
	case "core.rich-text":
		if version != 1 {
			return raw, 0, nil
		}
		nextDoc, n, snips := replaceRichTextDocument(attrs["document"], find, replace, caseSensitive, maxSnippets)
		if n > 0 {
			attrs["document"] = nextDoc
			count, snippets = n, snips
		}
	default:
		return raw, 0, nil
	}

	if count == 0 {
		return raw, 0, nil
	}
	encodedAttrs, err := json.Marshal(attrs)
	if err != nil {
		return raw, 0, nil
	}
	block["attrs"] = encodedAttrs
	encodedBlock, err := json.Marshal(block)
	if err != nil {
		return raw, 0, nil
	}
	return encodedBlock, count, snippets
}

func replaceJSONStringField(obj map[string]json.RawMessage, key, find, replace string, caseSensitive bool, maxSnippets int) (int, []string) {
	raw, ok := obj[key]
	if !ok {
		return 0, nil
	}
	var text string
	if err := json.Unmarshal(raw, &text); err != nil {
		return 0, nil
	}
	next, n, snips := replaceLiteralString(text, find, replace, caseSensitive, maxSnippets)
	if n == 0 {
		return 0, nil
	}
	encoded, err := json.Marshal(next)
	if err != nil {
		return 0, nil
	}
	obj[key] = encoded
	return n, snips
}

func replaceRichTextDocument(raw json.RawMessage, find, replace string, caseSensitive bool, maxSnippets int) (json.RawMessage, int, []string) {
	var doc map[string]json.RawMessage
	if err := json.Unmarshal(raw, &doc); err != nil {
		return raw, 0, nil
	}
	var docType string
	if err := json.Unmarshal(doc["type"], &docType); err != nil || docType != "doc" {
		return raw, 0, nil
	}
	var paragraphs []json.RawMessage
	if err := json.Unmarshal(doc["content"], &paragraphs); err != nil || len(paragraphs) == 0 {
		return raw, 0, nil
	}

	total := 0
	var snippets []string
	rem := func() int {
		if maxSnippets <= len(snippets) {
			return 0
		}
		return maxSnippets - len(snippets)
	}

	for pIdx, rawPara := range paragraphs {
		var para map[string]json.RawMessage
		if err := json.Unmarshal(rawPara, &para); err != nil {
			continue
		}
		var paraType string
		if err := json.Unmarshal(para["type"], &paraType); err != nil || paraType != "paragraph" {
			continue
		}
		var runs []json.RawMessage
		if err := json.Unmarshal(para["content"], &runs); err != nil || len(runs) == 0 {
			continue
		}
		paraChanged := false
		nextRuns := make([]json.RawMessage, 0, len(runs))
		for _, rawRun := range runs {
			var run map[string]json.RawMessage
			if err := json.Unmarshal(rawRun, &run); err != nil {
				nextRuns = append(nextRuns, rawRun)
				continue
			}
			var runType string
			if err := json.Unmarshal(run["type"], &runType); err != nil || runType != "text" {
				nextRuns = append(nextRuns, rawRun)
				continue
			}
			var text string
			if err := json.Unmarshal(run["text"], &text); err != nil {
				nextRuns = append(nextRuns, rawRun)
				continue
			}
			nextText, n, snips := replaceLiteralString(text, find, replace, caseSensitive, rem())
			if n == 0 {
				nextRuns = append(nextRuns, rawRun)
				continue
			}
			paraChanged = true
			total += n
			snippets = append(snippets, snips...)
			// Native rich-text validation forbids empty text runs; omit the run if deletion emptied it.
			if nextText == "" {
				continue
			}
			encodedText, err := json.Marshal(nextText)
			if err != nil {
				nextRuns = append(nextRuns, rawRun)
				continue
			}
			run["text"] = encodedText
			encodedRun, err := json.Marshal(run)
			if err != nil {
				nextRuns = append(nextRuns, rawRun)
				continue
			}
			nextRuns = append(nextRuns, encodedRun)
		}
		if !paraChanged {
			continue
		}
		encodedRuns, err := json.Marshal(nextRuns)
		if err != nil {
			continue
		}
		para["content"] = encodedRuns
		encodedPara, err := json.Marshal(para)
		if err != nil {
			continue
		}
		paragraphs[pIdx] = encodedPara
	}
	if total == 0 {
		return raw, 0, nil
	}
	encodedParagraphs, err := json.Marshal(paragraphs)
	if err != nil {
		return raw, 0, nil
	}
	doc["content"] = encodedParagraphs
	encodedDoc, err := json.Marshal(doc)
	if err != nil {
		return raw, 0, nil
	}
	return encodedDoc, total, snippets
}

type textMatchSpan struct {
	start int
	end   int
}

func replaceLiteralString(src, find, replace string, caseSensitive bool, maxSnippets int) (string, int, []string) {
	if src == "" || find == "" {
		return src, 0, nil
	}
	spans := findLiteralSpans(src, find, caseSensitive)
	if len(spans) == 0 {
		return src, 0, nil
	}
	var out strings.Builder
	out.Grow(len(src) + len(spans)*(len(replace)-len(find)))
	var snippets []string
	last := 0
	for _, span := range spans {
		out.WriteString(src[last:span.start])
		out.WriteString(replace)
		last = span.end
		if len(snippets) < maxSnippets {
			snippets = append(snippets, formatReplaceSnippet(src, span.start, span.end, replace))
		}
	}
	out.WriteString(src[last:])
	return out.String(), len(spans), snippets
}

func findLiteralSpans(src, find string, caseSensitive bool) []textMatchSpan {
	if caseSensitive {
		var spans []textMatchSpan
		for pos := 0; pos <= len(src)-len(find); {
			idx := strings.Index(src[pos:], find)
			if idx < 0 {
				break
			}
			start := pos + idx
			end := start + len(find)
			spans = append(spans, textMatchSpan{start: start, end: end})
			pos = end
		}
		return spans
	}

	if isPureASCII(find) {
		lowerFind := asciiLowerBytes(find)
		n := len(lowerFind)
		var spans []textMatchSpan
		for pos := 0; pos <= len(src)-n; {
			if asciiEqualFoldAt(src, pos, lowerFind) {
				spans = append(spans, textMatchSpan{start: pos, end: pos + n})
				pos += n
			} else {
				pos++
			}
		}
		return spans
	}

	findRunes := []rune(find)
	n := len(findRunes)
	if n == 0 {
		return nil
	}
	srcRunes := make([]rune, 0, utf8.RuneCountInString(src))
	offsets := make([]int, 0, utf8.RuneCountInString(src)+1)
	for i, r := range src {
		srcRunes = append(srcRunes, r)
		offsets = append(offsets, i)
	}
	offsets = append(offsets, len(src))

	var spans []textMatchSpan
	for i := 0; i <= len(srcRunes)-n; {
		if runeSliceEqualFold(srcRunes[i:i+n], findRunes) {
			spans = append(spans, textMatchSpan{start: offsets[i], end: offsets[i+n]})
			i += n
		} else {
			i++
		}
	}
	return spans
}

func isPureASCII(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] >= utf8.RuneSelf {
			return false
		}
	}
	return true
}

func asciiLowerBytes(s string) []byte {
	out := make([]byte, len(s))
	for i := 0; i < len(s); i++ {
		b := s[i]
		if b >= 'A' && b <= 'Z' {
			b += 'a' - 'A'
		}
		out[i] = b
	}
	return out
}

func asciiEqualFoldAt(src string, pos int, lowerFind []byte) bool {
	for i, want := range lowerFind {
		b := src[pos+i]
		if b >= 'A' && b <= 'Z' {
			b += 'a' - 'A'
		}
		if b != want {
			return false
		}
	}
	return true
}

func runeSliceEqualFold(a, b []rune) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] == b[i] {
			continue
		}
		if unicode.ToLower(a[i]) != unicode.ToLower(b[i]) && unicode.ToUpper(a[i]) != unicode.ToUpper(b[i]) {
			return false
		}
	}
	return true
}

func formatReplaceSnippet(src string, start, end int, replace string) string {
	prefixRunes := []rune(src[:start])
	leadEllipsis := ""
	if len(prefixRunes) > bulkReplaceContextRunes {
		prefixRunes = prefixRunes[len(prefixRunes)-bulkReplaceContextRunes:]
		leadEllipsis = "…"
	}
	suffixRunes := []rune(src[end:])
	trailEllipsis := ""
	if len(suffixRunes) > bulkReplaceContextRunes {
		suffixRunes = suffixRunes[:bulkReplaceContextRunes]
		trailEllipsis = "…"
	}
	prefix := normalizeSnippetText(leadEllipsis + string(prefixRunes))
	suffix := normalizeSnippetText(string(suffixRunes) + trailEllipsis)
	matched := normalizeSnippetText(src[start:end])
	replaced := normalizeSnippetText(replace)
	return prefix + matched + suffix + " → " + prefix + replaced + suffix
}

func normalizeSnippetText(s string) string {
	return strings.NewReplacer("\r\n", " ", "\n", " ", "\r", " ", "\t", " ").Replace(s)
}
