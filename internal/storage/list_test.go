package storage

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/content"
)

func nativeListStorageBody(depth, total int) []byte {
	const listID = "019ab080-0000-7000-8000-000000000001"
	const link = `{"type":"text","text":"Глибина","marks":[{"type":"link","attrs":{"href":"/depth"}}]}`
	item := func(index int, run, nested string) string {
		return fmt.Sprintf(`{"id":"019ab080-0000-7000-8100-%012x","content":[%s]%s}`, index, run, nested)
	}
	list := func(items string) string {
		return `{"ordered":false,"items":[` + items + `]}`
	}
	root := item(depth, link, "")
	for i := depth - 1; i > 0; i-- {
		root = item(i, "", `,"list":`+list(root))
	}
	items := []string{root}
	for i := depth + 1; i <= total; i++ {
		items = append(items, item(i, fmt.Sprintf(`{"type":"text","text":"listword%04d"}`, i), ""))
	}
	return fmt.Appendf(nil, `{"format":"pressprout.blocks","version":1,"list_blocks":[%q],"blocks":[
		{"id":%q,"type":"core.list","version":1,"attrs":%s},
		{"id":"019ab080-0000-7000-8000-000000000002","type":"core.list","version":1,"attrs":%s},
		{"id":"019ab080-0000-7000-8000-000000000003","type":"core.paragraph","version":1,"attrs":{"text":"Neighbor"}}]}`,
		listID, listID, list(strings.Join(items, ",")), list(item(total+1, `{"type":"text","text":"historical"}`, "")))
}

func TestNativeListStorageValidation(t *testing.T) {
	body := nativeListStorageBody(8, 8)
	revision, err := prepareRevisionBody(body)
	if err != nil {
		t.Fatalf("deepest linked item did not fit the storage JSON depth: %v", err)
	}
	blocks := content.PublicBlocks(revision.json)
	if len(blocks) != 2 || strings.TrimSpace(blocks[0].Text) != "Глибина" || blocks[1].Text != "Neighbor" {
		t.Fatalf("unexpected visible blocks: %+v", blocks)
	}
	for _, invalid := range [][]byte{
		nativeListStorageBody(9, 9),
		[]byte(strings.Replace(string(body), "Глибина", `bad\u0000text`, 1)),
	} {
		if _, err := prepareRevisionBody(invalid); !errors.Is(err, ErrInvalid) {
			t.Fatalf("invalid native body was accepted: %v", err)
		}
	}
}

func testNativeListSearchProjection(t *testing.T, ctx context.Context, s *Store, site, actor, host uuid.UUID) {
	t.Helper()
	typeID := upgradeID(t)
	if err := s.ProvisionType(ctx, TypeDefinition{SiteID: site, TypeID: typeID, Namespace: "scale", Key: "native-list", Label: "Native list"}); err != nil {
		t.Fatal(err)
	}
	body := nativeListStorageBody(8, 1000)
	started := time.Now()
	draft, err := s.CreateDraft(ctx, CreateDraftInput{SiteID: site, TypeID: typeID, OwnerID: actor, EditorID: actor,
		Locale: "uk", Title: "List", Body: body})
	draftElapsed := time.Since(started)
	if err != nil {
		t.Fatal(err)
	}
	started = time.Now()
	_, err = s.Publish(ctx, PublishInput{PublicationChange: PublicationChange{SiteID: site, ContentID: draft.ContentID, ActorID: actor, ExpectedVersion: draft.Version},
		HostID: host, Revision: draft.Revision, Path: "/uk/native-list", Visibility: "public"})
	publishElapsed := time.Since(started)
	if err != nil {
		t.Fatal(err)
	}
	scope := EditorialScope{SiteID: site, Reach: LocaleReach("uk"), ContentID: draft.ContentID}
	query := ArchiveQuery{SiteID: site, HostID: host, TypeID: typeID, Locale: "uk", Limit: 2}
	for term, want := range map[string]int{"Глибина": 1, "listword1000": 1, "Neighbor": 1, "historical": 0} {
		drafts, err := s.SearchEditorial(ctx, scope, uuid.Nil, 2, term)
		if err != nil || len(drafts) != want || (want == 1 && drafts[0].DraftRevision != draft.Revision) {
			t.Fatalf("draft search for %q returned %d rows, want %d: %v", term, len(drafts), want, err)
		}
		published, err := s.SearchPublished(ctx, query, term)
		if err != nil || len(published) != want || (want == 1 && published[0].ContentID != draft.ContentID) {
			t.Fatalf("public search for %q returned %d rows, want %d: %v", term, len(published), want, err)
		}
	}
	t.Logf("native list with 1000 items at depth 8: draft=%s publish=%s", draftElapsed, publishElapsed)
}
