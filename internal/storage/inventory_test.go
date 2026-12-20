package storage

import (
	"database/sql"
	"database/sql/driver"
	"errors"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
)

type sessionInventoryRows struct{ hydrationRows }

func (*sessionInventoryRows) Columns() []string { return []string{"token_digest", "expires_at"} }

func TestSessionInventoryPastFirstPage(t *testing.T) {
	site, user := uuid.New(), uuid.New()
	store := &Store{engine: PostgreSQL, now: time.Now}
	expires := time.Now().UTC().Add(time.Hour)
	rows := &sessionInventoryRows{}
	store.db = sql.OpenDB(&hydrationConnector{query: func(query string, args []driver.NamedValue) (driver.Rows, error) {
		if strings.Contains(query, "LIMIT") || len(args) != 4 || args[0].Value != site.String() || args[1].Value != user.String() {
			return nil, errors.New("expected the live sessions of one account")
		}
		return rows, nil
	}})
	defer store.db.Close()
	for i := range InventoryPageSize + 1 {
		digest := [32]byte{}
		copy(digest[:], strconv.Itoa(i))
		rows.values = append(rows.values, []driver.Value{digest[:], expires})
	}
	// A malformed stored value must never reach the fixed-width conversion.
	rows.values = append(rows.values, []driver.Value{[]byte{1}, expires})
	seen := 0
	err := store.VisitUserSessions(t.Context(), site, user, [32]byte{}, func(session UserSession) bool {
		seen++
		return seen <= InventoryPageSize
	})
	if err != nil || seen != InventoryPageSize+1 {
		t.Fatalf("stopped after %d sessions: %v", seen, err)
	}
	if _, err := store.UserSessions(t.Context(), site, user); err == nil {
		t.Fatal("accepted a malformed stored session")
	}
}

func TestInventoryPageEdges(t *testing.T) {
	for _, n := range []int{0, 1, InventoryPageSize - 1, InventoryPageSize, InventoryPageSize + 1} {
		items := make([]int, n)
		for i := range items {
			items[i] = i
		}
		page := inventoryPage(items, strconv.Itoa)
		if len(page.Items) != min(n, InventoryPageSize) || (page.Next != "") != (n > InventoryPageSize) ||
			page.Next != "" && page.Next != strconv.Itoa(InventoryPageSize-1) {
			t.Fatalf("page of %d has %d items and next=%q", n, len(page.Items), page.Next)
		}
	}
	store := new(Store)
	for _, invalid := range []string{"-1", "not-a-cursor", "9223372036854775808_" + uuid.NewString()} {
		if _, err := store.ListWebhooks(t.Context(), uuid.New(), invalid); !errors.Is(err, ErrInvalid) {
			t.Fatalf("accepted webhook cursor %q", invalid)
		}
		if _, err := store.MailTemplates(t.Context(), uuid.New(), invalid); !errors.Is(err, ErrInvalid) {
			t.Fatalf("accepted template cursor %q", invalid)
		}
	}
}
