package mediaservice

import (
	"encoding/json"
	"github.com/RCooLeR/Pressprout/internal/storage"
	"strings"
	"testing"
)

func TestRightsHistoryBytePagination(t *testing.T) {
	items := make([]storage.MediaRights, 101)
	for i := range items {
		items[i] = storage.MediaRights{Revision: int64(101 - i), MediaRightsTerms: storage.MediaRightsTerms{
			Creator: strings.Repeat("<", 255), Credit: strings.Repeat("&", 255), License: strings.Repeat(">", 255), Source: strings.Repeat("&", 1024), UseScope: strings.Repeat("<", 1024),
		}}
	}
	page, err := rightsHistoryPage(items, 100)
	if err != nil {
		t.Fatal(err)
	}
	if len(page.Items) == 0 || len(page.Items) >= 100 || page.Next != page.Items[len(page.Items)-1].Revision {
		t.Fatal("byte-bound continuation missing")
	}
	body, err := json.Marshal(page)
	if err != nil || len(body) > BodyLimit {
		t.Fatal("rights page exceeded response bound", len(body), err)
	}
	rest, err := rightsHistoryPage(items[len(page.Items):], 100)
	if err != nil || len(rest.Items)+len(page.Items) != len(items) || rest.Next != 0 || rest.Items[0].Revision != page.Next-1 {
		t.Fatal("continuation lost a rights revision", err)
	}
}
