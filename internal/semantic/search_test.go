package semantic

import (
	"slices"
	"testing"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/storage"
)

func TestRankArticlesUsesCurrentEditionsAndExactMatches(t *testing.T) {
	edition := func(title string) storage.PublishedItem {
		return storage.PublishedItem{ContentID: uuid.New(), Title: title, Generation: 3, Revision: 2}
	}
	exact := edition("Кафе\u0301")
	overlap := edition("Coffee at the library")
	related := edition("Local roasting guide")
	stale := edition("Removed paragraph")
	staleCandidate := stale
	staleCandidate.Generation--
	stalePolicy := edition("Removed field row")
	stalePolicy.FieldPolicyVersion = 2
	oldFieldPolicy := stalePolicy
	oldFieldPolicy.FieldPolicyVersion = 1
	unavailable := edition("Other site")
	words := []storage.PublishedItem{overlap, exact, oldFieldPolicy}
	matching := related
	matching.Title, matching.Path = "Title from untrusted index", "/wrong"
	vectors := []storage.PublishedItem{unavailable, staleCandidate, matching, overlap, oldFieldPolicy}
	current := []storage.PublishedItem{exact, overlap, related, stale, stalePolicy}
	if got := rankArticles("  КАФЕ\u0301  ", uuid.Nil, words, vectors, current, 10); !slices.Equal(got, []storage.PublishedItem{exact, overlap, related}) {
		t.Fatalf("ranked results: %+v", got)
	}
	if got := rankArticles(stale.ContentID.String(), stale.ContentID, nil, nil, current, 1); !slices.Equal(got, []storage.PublishedItem{stale}) {
		t.Fatal("direct public identifier lookup failed")
	}
}
