package httpapi

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"testing"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/access"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

// Check saved draft covers the content of linked sections.
func TestPinnedSectionQualityHTTPContract(t *testing.T) {
	ctx, store := t.Context(), editorialAITestStore(t)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	site, typ := uuid.New(), uuid.New()
	must(store.ProvisionType(ctx, storage.TypeDefinition{SiteID: site, TypeID: typ, Namespace: "desk", Key: "article", Label: "Article"}))
	must(store.EnableReusableSections(ctx, site))
	identity, password := access.New(store), uuid.NewString()
	actor, err := identity.CreateUser(ctx, site, "quality-translator", password, access.Translator, "en", false)
	must(err)
	session, err := identity.SignIn(ctx, site, "quality-translator", password)
	must(err)
	create := func(typeID uuid.UUID, block string) storage.Snapshot {
		t.Helper()
		snap, err := store.CreateDraft(ctx, storage.CreateDraftInput{SiteID: site, TypeID: typeID, OwnerID: actor, EditorID: actor, Title: "Visit", Locale: "en",
			Body: fmt.Appendf(nil, `{"format":"pressprout.blocks","version":1,"blocks":[%s]}`, block)})
		must(err)
		return snap
	}
	section := create(storage.SectionTypeID(site), fmt.Sprintf(`{"id":%q,"type":"core.rich-text","version":1,"attrs":{"document":{"type":"doc","content":[{"type":"paragraph","content":[{"type":"text","text":"Read more","marks":[{"type":"link","attrs":{"href":"/retired"}}]}]}]}}}`, uuid.New()))
	article := create(typ, fmt.Sprintf(`{"id":%q,"type":"core.section","version":1,"attrs":{"section_id":%q,"revision":%d}}`, uuid.New(), section.ContentID, section.Revision))

	origin, err := url.Parse("https://desk.example")
	must(err)
	api, err := New(Config{SiteID: site, HostID: uuid.New(), Store: store, AdminOrigin: origin, PublicOrigin: origin, PublicHandler: http.NotFoundHandler()})
	must(err)
	request := editorialAIRequest(t, &api, origin)
	path := "/api/v1/content/" + article.ContentID.String() + "/quality"
	var checked map[string]any
	must(json.Unmarshal(request("POST", path+"/check", session.Token, versionTag(article.Version), struct{}{}, 200).Body.Bytes(), &checked))
	if checked["created"] != float64(1) || checked["unchecked_links"] != float64(0) || checked["unchecked_sections"] != float64(0) {
		t.Fatalf("the desk check missed a linked section: %v", checked)
	}
	var page struct {
		Items []storage.QualityFinding `json:"items"`
	}
	must(json.Unmarshal(request("GET", path+"?state=open", session.Token, "", nil, 200).Body.Bytes(), &page))
	if len(page.Items) != 1 || page.Items[0].Rule != "broken_local_link" || page.Items[0].Path != "/retired" {
		t.Fatalf("unexpected findings: %+v", page.Items)
	}
}
