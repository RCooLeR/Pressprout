package storage

import (
	"crypto/sha256"
	"database/sql"
	"database/sql/driver"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"
)

func TestWriteSearchTermsUpdatesCurrentPostings(t *testing.T) {
	old := longSearchTerms()
	changed := slices.Clone(old)
	changed[512] = "апостроф"
	slices.Sort(changed)
	t.Run("large one word edit", func(t *testing.T) {
		runSearchTermWrite(t, old, changed, 2, 1, 1, false, []string{"апостроф"}, []string{old[512]})
	})
	t.Run("same digest from preceding version", func(t *testing.T) {
		runSearchTermWrite(t, old, old, 2, 1, 0, false, nil, nil)
	})
	t.Run("same immutable revision", func(t *testing.T) {
		runSearchTermWrite(t, old, old, 1, 2, 0, false, nil, nil)
	})
	t.Run("empty", func(t *testing.T) {
		runSearchTermWrite(t, old, nil, 2, 1, 0, true, nil, nil)
	})
	t.Run("replacement with no overlap", func(t *testing.T) {
		replacement := make([]string, 101)
		for i := range replacement {
			replacement[i] = fmt.Sprintf("new%03d", i)
		}
		runSearchTermWrite(t, old, replacement, 2, 1, 1, true, replacement, nil)
	})
	t.Run("partially overlapping large replacement batches deletes", func(t *testing.T) {
		replacement := slices.Clone(old[250:])
		replacement = append(replacement, "апостроф")
		runSearchTermWrite(t, old, replacement, 2, 1, 1, false, []string{"апостроф"}, old[:250])
	})
}

func longSearchTerms() []string {
	words := make([]string, 1024)
	for i := range words {
		words[i] = fmt.Sprintf("word%04d", i)
	}
	return words
}

func searchTermDriverRows(terms []string) *publicationFixtureRows {
	values := make([][]driver.Value, len(terms))
	for i, term := range terms {
		values[i] = []driver.Value{[]byte(term)}
	}
	return &publicationFixtureRows{hydrationRows: hydrationRows{values: values}, columns: 1}
}

func runSearchTermWrite(t *testing.T, old, wanted []string, revision, generation int64, wantReads int, wantBulkDelete bool, wantAdded, wantRemoved []string) {
	t.Helper()
	// Build the persisted v80 digest independently of the current helper.
	var encoded []byte
	for _, term := range old {
		encoded = append(encoded, 0, 0, 0, byte(len(term)))
		encoded = append(encoded, term...)
	}
	oldDigest := sha256.Sum256(encoded)
	postings := searchTermDriverRows(old)
	state := make(map[string]bool, len(old))
	for _, term := range old {
		state[term] = true
	}
	var added, removed []string
	var reads, headers, loads int
	var bulkDelete bool
	s := &Store{engine: MySQL}
	s.db = sql.OpenDB(&hydrationConnector{
		query: func(query string, _ []driver.NamedValue) (driver.Rows, error) {
			switch {
			case strings.HasPrefix(query, "SELECT revision,publication_generation,terms_digest"):
				return &publicationFixtureRows{hydrationRows: hydrationRows{values: [][]driver.Value{{int64(1), int64(1), oldDigest[:]}}}, columns: 3}, nil
			case strings.HasPrefix(query, "SELECT term ") && strings.HasSuffix(query, "ORDER BY term"):
				reads++
				return postings, nil
			default:
				return nil, fmt.Errorf("unexpected query %s", query)
			}
		},
		exec: func(query string, args []driver.NamedValue) (driver.Result, error) {
			switch {
			case strings.HasPrefix(query, "UPDATE content_search_documents"):
				headers++
				if strings.Contains(query, "terms_digest") && !slices.Equal(args[2].Value.([]byte), searchTermsDigest(wanted)) {
					t.Fatal("header digest does not represent all new terms")
				}
			case strings.Contains(query, "AND term IN"):
				if len(args)-2 > searchTermBatchSize {
					t.Fatal("unbounded deletion batch")
				}
				for _, arg := range args[2:] {
					term := string(arg.Value.([]byte))
					removed = append(removed, term)
					delete(state, term)
				}
			case strings.HasPrefix(query, "DELETE FROM content_search_terms"):
				bulkDelete = true
				clear(state)
			case strings.HasPrefix(query, "INSERT INTO content_search_terms"):
				if len(args)/3 > searchTermBatchSize {
					t.Fatal("unbounded insertion batch")
				}
				for i := 2; i < len(args); i += 3 {
					term := string(args[i].Value.([]byte))
					if state[term] {
						t.Fatalf("rewrote retained term %q", term)
					}
					added = append(added, term)
					state[term] = true
				}
			default:
				return nil, fmt.Errorf("unexpected mutation %s", query)
			}
			return driver.RowsAffected(1), nil
		},
	})
	defer s.db.Close()
	tx, err := s.db.BeginTx(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	if err := s.writeSearchTerms(t.Context(), tx, uuid.New(), searchPublicScope, revision, generation, func() ([]string, error) {
		loads++
		return wanted, nil
	}); err != nil {
		t.Fatal(err)
	}
	if headers != 1 || reads != wantReads || bulkDelete != wantBulkDelete || !slices.Equal(added, wantAdded) || !slices.Equal(removed, wantRemoved) {
		t.Fatalf("unexpected posting work: headers=%d reads=%d bulk_delete=%t added=%d removed=%d", headers, reads, bulkDelete, len(added), len(removed))
	}
	if revision == 1 && loads != 0 {
		t.Fatal("unchanged revision unnecessarily loaded the term source")
	}
	if len(state) != len(wanted) {
		t.Fatal("posting count mismatch")
	}
	for _, term := range wanted {
		if !state[term] {
			t.Fatalf("posting %q missing", term)
		}
	}
}

func BenchmarkSearchTermChangesOneWord(b *testing.B) {
	old := longSearchTerms()
	postings := searchTermDriverRows(old).values
	changed := slices.Clone(old)
	changed[512] = "апостроф"
	slices.Sort(changed)
	s := &Store{engine: MySQL}
	s.db = sql.OpenDB(&hydrationConnector{query: func(_ string, _ []driver.NamedValue) (driver.Rows, error) {
		return &publicationFixtureRows{hydrationRows: hydrationRows{values: postings}, columns: 1}, nil
	}})
	defer s.db.Close()
	tx, err := s.db.BeginTx(b.Context(), nil)
	if err != nil {
		b.Fatal(err)
	}
	defer tx.Rollback()
	id := s.id(uuid.New())
	for b.Loop() {
		added, removed, replace, err := s.searchTermChanges(b.Context(), tx, id, searchDraftScope, changed)
		if err != nil || replace || len(added) != 1 || len(removed) != 1 {
			b.Fatalf("unexpected edit: added=%d removed=%d replace=%t error=%v", len(added), len(removed), replace, err)
		}
	}
}
