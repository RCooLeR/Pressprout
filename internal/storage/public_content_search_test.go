package storage

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/google/uuid"
)

func TestPublicContentSearchContract(t *testing.T) {
	ctx, db, _, _ := contractStore(t, false)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	site, host, kind, other, actor := uuid.New(), uuid.New(), uuid.New(), uuid.New(), uuid.New()
	root := FieldDefinition{ID: uuid.New(), Key: "cards", Kind: "container", Layout: "flexible", OneLayout: true, Public: true}
	card := FieldDefinition{ID: uuid.New(), ParentID: root.ID, Key: "card", Kind: "container", Layout: "layout", Public: true}
	prose := FieldDefinition{ID: uuid.New(), ParentID: card.ID, Key: "description", Kind: "text", Public: true, Searchable: true}
	def := TypeDefinition{SiteID: site, TypeID: kind, Namespace: "site", Key: "docs", Label: "Docs", Fields: []FieldDefinition{root, card, prose}}
	must(db.ProvisionType(ctx, def))
	must(db.ProvisionType(ctx, TypeDefinition{SiteID: site, TypeID: other, Namespace: "site", Key: "news", Label: "News"}))
	rowID, rootID, cardID := uuid.New(), uuid.New(), uuid.New()
	value := "roworchid"
	values := []FieldValue{{ID: rootID, FieldID: root.ID, RowID: &rowID, Kind: "container", State: "container", Layout: &root.Layout}, {ID: cardID, FieldID: card.ID, ParentID: &rootID, RowID: new(uuid.New()), Kind: "container", State: "container", Layout: &card.Layout}, {ID: uuid.New(), FieldID: prose.ID, ParentID: &cardID, Kind: "text", State: "scalar", Text: &value}}
	block := uuid.NewString()
	body := fmt.Appendf(nil, `{"format":"pressprout.blocks","version":1,"field_row_blocks":[%q],"blocks":[{"id":%q,"type":"core.paragraph","version":1,"attrs":{"text":"sharedneedle"}},{"id":%q,"type":"core.field-row","version":1,"attrs":{"field_id":%q,"row_id":%q}}]}`, block, uuid.NewString(), block, root.ID.String(), rowID.String())
	draft, err := db.CreateDraft(ctx, CreateDraftInput{SiteID: site, TypeID: kind, OwnerID: actor, EditorID: actor, Locale: "en", Title: "Public docs", Body: body, Values: values})
	must(err)
	publish := func(item Snapshot, visibility string, h uuid.UUID) {
		t.Helper()
		_, err := db.Publish(ctx, PublishInput{PublicationChange: PublicationChange{SiteID: site, ContentID: item.ContentID, ActorID: actor, ExpectedVersion: item.Version}, HostID: h, Revision: item.Revision, Visibility: visibility, Path: "/" + item.ContentID.String()})
		must(err)
	}
	publish(draft, "public", host)
	for _, v := range []struct {
		vis  string
		host uuid.UUID
	}{{"public", host}, {"private", host}, {"public", uuid.New()}} {
		item, err := db.CreateDraft(ctx, CreateDraftInput{SiteID: site, TypeID: other, OwnerID: actor, EditorID: actor, Locale: "en", Title: "sharedneedle", Body: []byte("[]")})
		must(err)
		publish(item, v.vis, v.host)
	}
	base := PublicContentQuery{SiteID: site, HostID: host, Locale: "en", Namespace: "site", TypeKey: "docs", Limit: 2}
	selected, err := db.ResolvePublicSearchType(ctx, base)
	must(err)
	search := ArchiveQuery{SiteID: site, HostID: host, Locale: "en", TypeID: selected.ID, Limit: 2}
	hits, _, err := db.SearchPublishedPage(ctx, search, "sharedneedle", false)
	must(err)
	if len(hits) != 1 || hits[0].ContentID != draft.ContentID {
		t.Fatal("type not applied before search page")
	}
	summaries, err := db.RecheckPublicSearch(ctx, base, uuid.Nil, selected, hits)
	must(err)
	if len(summaries) != 1 || summaries[0].Type.Key != "docs" {
		t.Fatal("current public summary missing")
	}
	placed, _, err := db.SearchPublishedPage(ctx, search, "roworchid", false)
	must(err)
	if len(placed) != 1 {
		t.Fatal("placed public field not indexed")
	}
	def.Fields[2].Public = false
	def.Fields[2].Searchable = false
	_, err = db.UpdateTypeSchema(ctx, def, 1)
	must(err)
	if _, err = db.RecheckPublicSearch(ctx, base, uuid.Nil, selected, placed); !errors.Is(err, ErrInvalid) {
		t.Fatal("typed cursor policy not invalidated")
	}
	wildcard := base
	wildcard.Namespace = ""
	wildcard.TypeKey = ""
	current, err := db.RecheckPublicSearch(ctx, wildcard, uuid.Nil, PublicSearchType{}, placed)
	must(err)
	if len(current) != 0 {
		t.Fatal("old field-policy search candidate survived recheck")
	}
	selected, err = db.ResolvePublicSearchType(ctx, base)
	must(err)
	hits, _, err = db.SearchPublishedPage(ctx, search, "roworchid", false)
	must(err)
	if len(hits) != 0 {
		t.Fatal("revoked field remained searchable")
	}
	must(db.Unpublish(ctx, PublicationChange{SiteID: site, ContentID: draft.ContentID, ActorID: actor, ExpectedVersion: 2}))
	current, err = db.RecheckPublicSearch(ctx, wildcard, uuid.Nil, PublicSearchType{}, placed)
	must(err)
	if len(current) != 0 {
		t.Fatal("withdrawn search candidate survived")
	}
	if _, err = db.ResolvePublicSearchType(ctx, base); !errors.Is(err, ErrNotFound) {
		t.Fatal("private-only type was exposed")
	}
	if _, err = db.RecheckPublicSearch(ctx, wildcard, uuid.New(), PublicSearchType{}, nil); !errors.Is(err, ErrRestoreMaintenance) {
		t.Fatal("restore epoch was not rechecked")
	}
	epoch := uuid.New()
	_, err = db.db.ExecContext(ctx, db.bind("INSERT INTO "+db.restoreTable()+"(singleton,site_id,cache_epoch,runtime_digest,phase) VALUES(1,?,?,?,'ready')"), site.String(), epoch.String(), strings.Repeat("0", 64))
	must(err)
	if _, err = db.RecheckPublicSearch(ctx, wildcard, epoch, PublicSearchType{}, nil); err != nil {
		t.Fatal("ready restore epoch refused")
	}
	if _, err = db.RecheckPublicSearch(ctx, wildcard, uuid.Nil, PublicSearchType{}, nil); !errors.Is(err, ErrRestoreMaintenance) {
		t.Fatal("old restore epoch accepted")
	}
	_, err = db.db.ExecContext(ctx, "UPDATE "+db.restoreTable()+" SET phase='restoring' WHERE singleton=1")
	must(err)
	if _, err = db.RecheckPublicSearch(ctx, wildcard, epoch, PublicSearchType{}, nil); !errors.Is(err, ErrRestoreMaintenance) {
		t.Fatal("restore maintenance did not stop search")
	}
}
