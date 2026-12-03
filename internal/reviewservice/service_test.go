package reviewservice

import (
	"testing"

	"github.com/google/uuid"
)

func TestEditorialReviewPageGrammar(t *testing.T) {
	id := uuid.New()
	after, limit, err := ParsePage("after=" + id.String() + "&limit=999")
	if err != nil || after != id || limit != 100 {
		t.Fatal("native page cap changed")
	}
	for _, raw := range []string{"pending=true", "limit=0", "after=bad", "limit=1&limit=2", "after=", "limit=%ZZ"} {
		if _, _, err := ParsePage(raw); err == nil {
			t.Fatal("invalid review query accepted", raw)
		}
	}
	page := Paginate([]uuid.UUID{id, uuid.New()}, 1, func(v uuid.UUID) uuid.UUID { return v })
	if len(page.Items) != 1 || page.Next != id {
		t.Fatal("cursor changed")
	}
	if Paginate([]uuid.UUID(nil), 1, func(v uuid.UUID) uuid.UUID { return v }).Items == nil {
		t.Fatal("empty page null")
	}
}
