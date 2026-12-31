package storage

import (
	"context"
	"fmt"
	"iter"
	"maps"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/google/uuid"
	"golang.org/x/text/cases"
	"golang.org/x/text/unicode/norm"

	"github.com/RCooLeR/Pressprout/internal/content"
)

// MaxSearchQueryBytes bounds both the incoming UTF-8 query and an indexed term.
const MaxSearchQueryBytes = 256

const maxSearchWords = 8
const maxSearchPairs = 24

// ErrSearchPairs identifies text whose overlapping pairs exceed the query budget.
var ErrSearchPairs = fmt.Errorf("%w: too many search pairs", ErrInvalid)

var searchApostrophes = strings.NewReplacer("’", "'", "ʼ", "'")

// searchWords preserves accents and internal apostrophes. The same normalizer
// runs before both writes and lookups, independent of the database collation.
func searchWords(value string, index bool) iter.Seq[string] {
	return func(yield func(string) bool) {
		// Decompose before folding so canonically equivalent combining marks
		// keep the same order even when a fold turns a mark into a letter.
		decomposed := norm.NFD.String(searchApostrophes.Replace(value))
		text := norm.NFC.String(cases.Fold().String(decomposed))
		start := -1
		// Index individual characters and overlapping pairs. Query pairs
		// preserve adjacency for short searches such as 東京.
		previous, single := -1, false
		for offset, r := range text {
			if unsegmentedLetter(r) {
				if start >= 0 && !yield(text[start:offset]) {
					return
				}
				start = -1
				if previous >= 0 && !yield(text[previous:offset+utf8.RuneLen(r)]) {
					return
				}
				if index && !yield(text[offset:offset+utf8.RuneLen(r)]) {
					return
				}
				single = previous < 0
				previous = offset
				continue
			}
			if single && !index && !yield(text[previous:offset]) {
				return
			}
			previous, single = -1, false
			if unicode.IsLetter(r) || unicode.IsNumber(r) {
				if start < 0 {
					start = offset
				}
				continue
			}
			if start < 0 || unicode.IsMark(r) {
				continue
			}
			if r == '\'' {
				next, _ := utf8.DecodeRuneInString(text[offset+1:])
				if !unsegmentedLetter(next) && (unicode.IsLetter(next) || unicode.IsNumber(next)) {
					continue
				}
			}
			if !yield(text[start:offset]) {
				return
			}
			start = -1
		}
		if single && !index {
			yield(text[previous:])
		}
		if start >= 0 {
			yield(text[start:])
		}
	}
}

func unsegmentedLetter(r rune) bool {
	return r >= 0x3000 && (unicode.In(r, unicode.Han, unicode.Hiragana, unicode.Katakana) || r == 'ー')
}

func documentSearchTerms(title string, body []byte) []string {
	return readSearchProjection(title, body).words
}

func readSearchProjection(title string, body []byte) searchProjectionTerms {
	text, excerpt := content.SearchText(body)
	return searchProjectionTerms{words: collectSearchTerms(title, text), excerpt: excerpt}
}

func legacyDocumentSearchTerms(title string, body []byte) []string {
	return collectSearchTerms(title, func(yield func(string) bool) {
		for _, block := range content.PublicBlocks(body) {
			if !yield(block.Text) {
				return
			}
		}
	})
}

func collectSearchTerms(title string, texts iter.Seq[string]) []string {
	words := make(map[string]struct{})
	add := func(text string) {
		for word := range searchWords(text, true) {
			if len(word) <= MaxSearchQueryBytes {
				words[word] = struct{}{}
			}
		}
	}
	add(title)
	for text := range texts {
		add(text)
	}
	return slices.Sorted(maps.Keys(words))
}

// ValidateSearchQuery accepts a blank field for a search form. Searches
// themselves require at least one word and match all distinct words.
func ValidateSearchQuery(text string) error {
	_, err := querySearchTerms(text)
	return err
}

func querySearchTerms(text string) ([]string, error) {
	if len(text) > MaxSearchQueryBytes || !utf8.ValidString(text) || strings.IndexFunc(text, unicode.IsControl) >= 0 {
		return nil, ErrInvalid
	}
	if strings.TrimSpace(text) == "" {
		return nil, nil
	}
	var words []string
	pairs := 0
	for word := range searchWords(text, false) {
		if len(word) > MaxSearchQueryBytes {
			return nil, ErrInvalid
		}
		if !slices.Contains(words, word) {
			first, size := utf8.DecodeRuneInString(word)
			if unsegmentedLetter(first) && size < len(word) {
				if pairs == maxSearchPairs {
					return nil, ErrSearchPairs
				}
				pairs++
			} else if len(words)-pairs == maxSearchWords {
				return nil, ErrInvalid
			}
			words = append(words, word)
		}
	}
	if len(words) == 0 {
		return nil, ErrInvalid
	}
	return words, nil
}

// HasDefinitionSubject reports whether keyword search can retry a question
// using just its subject.
func HasDefinitionSubject(text string) bool {
	return len(definitionSearchSubject(text)) > 0
}

// definitionSearchSubject strips only an initial supported question phrase.
// The remaining subject still uses the ordinary whole-word intersection.
func definitionSearchSubject(text string) []string {
	text = strings.TrimSpace(text)
	firstEnd := strings.IndexFunc(text, unicode.IsSpace)
	if firstEnd < 0 {
		return nil
	}
	first := text[:firstEnd]
	english, ukrainian := strings.EqualFold(first, "what"), strings.EqualFold(first, "що")
	if !english && !ukrainian {
		return nil
	}
	rest := strings.TrimLeftFunc(text[firstEnd:], unicode.IsSpace)
	secondEnd := strings.IndexFunc(rest, func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsNumber(r) && !unicode.IsMark(r) && r != '\'' && r != '’' && r != 'ʼ'
	})
	if secondEnd < 0 {
		return nil
	}
	second := rest[:secondEnd]
	if !(english && (strings.EqualFold(second, "is") || strings.EqualFold(second, "are"))) &&
		!(ukrainian && strings.EqualFold(second, "таке")) {
		return nil
	}
	words, err := querySearchTerms(rest[secondEnd:])
	if err != nil {
		return nil
	}
	return words
}

// SearchPublished returns canonical public selections on the requested host
// and locale. Call SearchPublishedPage when continuing a subject-only page.
func (s *Store) SearchPublished(ctx context.Context, q ArchiveQuery, text string) ([]PublishedItem, error) {
	items, _, err := s.SearchPublishedPage(ctx, q, text, false)
	return items, err
}

// SearchPublishedPage returns the keyword page and whether it uses the
// definition subject alone. The caller carries that flag in the next cursor.
// A zero-valued or legacy cursor always continues the literal intersection.
func (s *Store) SearchPublishedPage(ctx context.Context, q ArchiveQuery, text string, subjectCursor bool) ([]PublishedItem, bool, error) {
	words, err := publicSearchTerms(q, text)
	if err != nil {
		return nil, false, err
	}
	if subjectCursor {
		subject := definitionSearchSubject(text)
		if q.After == nil || len(subject) == 0 {
			return nil, false, ErrInvalid
		}
		items, err := s.listPublished(ctx, q, uuid.Nil, nil, subject)
		return items, true, err
	}
	items, err := s.listPublished(ctx, q, uuid.Nil, nil, words)
	if err != nil || len(items) != 0 || q.After != nil {
		return items, false, err
	}
	subject := definitionSearchSubject(text)
	if len(subject) == 0 {
		return items, false, nil
	}
	items, err = s.listPublished(ctx, q, uuid.Nil, nil, subject)
	return items, true, err
}

// SearchPublishedLiteral supplies the complete-query keyword candidates for
// healthy hybrid ranking. It never strips a definition phrase.
func (s *Store) SearchPublishedLiteral(ctx context.Context, q ArchiveQuery, text string) ([]PublishedItem, error) {
	words, err := publicSearchTerms(q, text)
	if err != nil {
		return nil, err
	}
	return s.listPublished(ctx, q, uuid.Nil, nil, words)
}

func publicSearchTerms(q ArchiveQuery, text string) ([]string, error) {
	words, err := querySearchTerms(text)
	if err != nil || len(words) == 0 || q.HostID == uuid.Nil || q.Limit > 251 {
		return nil, ErrInvalid
	}
	return words, nil
}

var likePatternEscaper = strings.NewReplacer("!", "!!", "%", "!%", "_", "!_")

func escapeLikePattern(s string) string {
	return likePatternEscaper.Replace(s)
}

// titleMatchRankSQL returns a portable CASE expression and its 3 bound
// arguments ranking exact title match (0), prefix match (1), substring match
// (2), and other matches (3). column must be a fixed SQL identifier.
func titleMatchRankSQL(column, rawQuery string) (string, []any) {
	needle := strings.ToLower(strings.TrimSpace(rawQuery))
	escaped := escapeLikePattern(needle)
	expr := "CASE WHEN LOWER(" + column + ")=? THEN 0" +
		" WHEN LOWER(" + column + ") LIKE ? ESCAPE '!' THEN 1" +
		" WHEN LOWER(" + column + ") LIKE ? ESCAPE '!' THEN 2" +
		" ELSE 3 END"
	return expr, []any{needle, escaped + "%", "%" + escaped + "%"}
}

// SearchEditorial resolves matches against the current draft within precisely
// the same grant restrictions and keyset order as the ordinary article list.
func (s *Store) SearchEditorial(ctx context.Context, scope EditorialScope, after uuid.UUID, limit int, text string) ([]EditorialItem, error) {
	words, err := querySearchTerms(text)
	if err != nil || len(words) == 0 || scope.SiteID == uuid.Nil || limit < 1 || limit > 101 {
		return nil, ErrInvalid
	}
	query, args := s.editorialSearchSQL(scope, after, limit, words, text)
	return s.readEditorialItems(ctx, scope.SiteID, query, args, limit)
}

func (s *Store) editorialSearchSQL(scope EditorialScope, after uuid.UUID, limit int, words []string, rawQuery string) (string, []any) {
	if after == uuid.Nil {
		rankExpr, rankArgs := titleMatchRankSQL("rev.title", rawQuery)
		page := `SELECT seed.content_id,` + rankExpr + ` AS title_rank FROM content_search_terms seed
			JOIN content_items active ON active.content_id=seed.content_id AND active.site_id=? AND active.trashed=FALSE
			JOIN content_search_documents d ON d.content_id=active.content_id AND d.scope='draft'
				AND d.revision=active.draft_revision AND d.publication_generation=0
			JOIN content_types kind ON kind.type_id=active.type_id AND kind.site_id=active.site_id AND kind.provisioning_state='active'
			JOIN article_revisions rev ON rev.content_id=active.content_id AND rev.revision=active.draft_revision
			WHERE seed.scope='draft' AND seed.term=?`
		args := append(rankArgs, s.id(scope.SiteID), []byte(words[0]))
		if scope.ContentID != uuid.Nil {
			page += " AND seed.content_id=?"
			args = append(args, s.id(scope.ContentID))
		}
		predicates, terms := searchWordPredicates("seed.content_id", searchDraftScope, words[1:])
		page += predicates
		args = append(args, terms...)
		if scope.TypeID != uuid.Nil {
			page += " AND active.type_id=?"
			args = append(args, s.id(scope.TypeID))
		}
		if scope.TypeKey != "" {
			page += " AND kind.api_key=?"
			args = append(args, scope.TypeKey)
		}
		if clause, tkArgs := typeKeysClause("kind", scope.TypeKeys); clause != "" {
			page += " AND " + clause
			args = append(args, tkArgs...)
		}
		if clause, reachArgs := s.reachWhere(scope.effectiveReach(), "active"); clause != "" {
			page += " AND " + clause
			args = append(args, reachArgs...)
		}
		page += " ORDER BY title_rank,seed.content_id LIMIT ?"
		query := editorialSummarySQL + " JOIN (" + page + ") found ON found.content_id=i.content_id ORDER BY found.title_rank,found.content_id"
		return query, append(args, limit)
	}
	// Within one term, postings are already in the desk's content-ID order.
	// Apply every access and revision check before taking the page, then load
	// summaries only for the winners in the same SQL statement and snapshot.
	page := `SELECT seed.content_id FROM content_search_terms seed WHERE seed.scope='draft' AND seed.term=?`
	args := []any{[]byte(words[0])}
	if scope.ContentID != uuid.Nil {
		page += " AND seed.content_id=?"
		args = append(args, s.id(scope.ContentID))
	}
	page += " AND seed.content_id>?"
	args = append(args, s.id(after))
	predicates, terms := searchWordPredicates("seed.content_id", searchDraftScope, words[1:])
	page += predicates
	args = append(args, terms...)
	// The scalar lookup matches at most one row. Keeping it correlated lets
	// a frequent word stop after one page instead of sorting every matching
	// article and its joined revision before LIMIT.
	page += ` AND (SELECT 1 FROM content_items active
		JOIN content_search_documents d ON d.content_id=active.content_id AND d.scope='draft'
			AND d.revision=active.draft_revision AND d.publication_generation=0
		JOIN content_types kind ON kind.type_id=active.type_id AND kind.site_id=active.site_id AND kind.provisioning_state='active'
		WHERE active.content_id=seed.content_id AND active.site_id=? AND active.trashed=FALSE`
	args = append(args, s.id(scope.SiteID))
	if scope.TypeID != uuid.Nil {
		page += " AND active.type_id=?"
		args = append(args, s.id(scope.TypeID))
	}
	if scope.TypeKey != "" {
		page += " AND kind.api_key=?"
		args = append(args, scope.TypeKey)
	}
	if clause, tkArgs := typeKeysClause("kind", scope.TypeKeys); clause != "" {
		page += " AND " + clause
		args = append(args, tkArgs...)
	}
	if clause, reachArgs := s.reachWhere(scope.effectiveReach(), "active"); clause != "" {
		page += " AND " + clause
		args = append(args, reachArgs...)
	}
	page += ") IS NOT NULL ORDER BY seed.content_id LIMIT ?"
	return editorialPageSQL(page), append(args, limit)
}

func publicSearchPredicates(words []string) (string, []any) {
	return publicSearchPredicatesWithPolicy(words, true)
}

const currentPlacedSearchPolicy = `d.field_policy_version=(SELECT active_schema_version FROM content_types t
	WHERE t.site_id=p.site_id AND t.type_id=p.type_id) AND NOT EXISTS (
	SELECT 1 FROM reading_posts_pages pp WHERE pp.site_id=p.site_id AND pp.host_id=p.host_id
	AND pp.locale=p.locale AND pp.content_id=p.content_id)`

func publicSearchPredicatesWithPolicy(words []string, verifyFieldPolicy bool) (string, []any) {
	const selection = ` AND EXISTS (SELECT 1 FROM content_search_documents d WHERE d.content_id=p.content_id
		AND d.scope='public' AND d.revision=p.revision AND d.publication_generation=p.publication_generation`
	policy := ""
	if verifyFieldPolicy {
		policy = " AND (d.field_policy_version=0 OR (" + currentPlacedSearchPolicy + "))"
	}
	predicates, args := searchWordPredicates("p.content_id", searchPublicScope, words)
	return selection + policy + ")" + predicates, args
}

// The column and scope are fixed by the two query builders. Separate term
// lookups let the optimizer start with a selective word or with the next
// authorized article on an ordered page. Only values become parameters.
func searchWordPredicates(column, scope string, words []string) (string, []any) {
	clause := " AND " + column + " IN (SELECT st.content_id FROM content_search_terms st WHERE st.scope='" + scope + "' AND st.term=?)"
	args := make([]any, len(words))
	for i, word := range words {
		args[i] = []byte(word)
	}
	return strings.Repeat(clause, len(words)), args
}
